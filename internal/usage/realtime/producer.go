package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"

	"cursor/internal/appdata"
	"github.com/google/uuid"
)

const DefaultSequenceLeaseSize uint64 = 1 << 32
const maxOutOfOrderDurable uint64 = 1024

var ErrDurableSequenceWindowExceeded = errors.New("producer durable sequence exceeds tracking window")

type producerState struct {
	ProducerID            string `json:"producer_id"`
	ReservedThrough       uint64 `json:"reserved_high"`
	DurablySpooledThrough uint64 `json:"durably_spooled"`
}

// ProducerSequencer allocates request-path sequences using atomics only.
type ProducerSequencer struct {
	statePath   string
	producerID  string
	name        string
	leaseSize   uint64
	next        atomic.Uint64
	reserved    atomic.Uint64
	durable     atomic.Uint64
	leaseMu     sync.Mutex
	durableSeen map[uint64]struct{}
	restartLoss *SequenceGap
}

var producerSequencers sync.Map

// OpenProducerSequencer durably reserves a lease before returning.
func OpenProducerSequencer(name string, leaseSize ...uint64) (*ProducerSequencer, error) {
	size := DefaultSequenceLeaseSize
	if len(leaseSize) != 0 && leaseSize[0] != 0 {
		size = leaseSize[0]
	}
	path, err := appdata.UsageProducerStatePath(name)
	if err != nil {
		return nil, err
	}
	directory, err := producerStateRelative(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if err := appdata.EnsureUsageSubdir(directory); err != nil {
		return nil, fmt.Errorf("prepare producer state directory: %w", err)
	}
	lock, err := acquireProducerStateLock(path)
	if err != nil {
		return nil, fmt.Errorf("acquire producer state lock: %w", err)
	}
	defer lock.Release()
	state, err := loadProducerState(path)
	if err != nil {
		return nil, fmt.Errorf("load producer state: %w", err)
	}
	if state.ProducerID == "" {
		state.ProducerID = uuid.NewString()
	}
	if state.DurablySpooledThrough > state.ReservedThrough {
		return nil, fmt.Errorf("producer durable watermark exceeds reserved watermark")
	}
	previousHigh := state.ReservedThrough
	loss := potentialRestartLoss(name, state)
	if err := reserveProducerState(path, &state, size); err != nil {
		return nil, fmt.Errorf("reserve producer state: %w", err)
	}
	sequencer := &ProducerSequencer{
		statePath: path, producerID: state.ProducerID, name: name,
		leaseSize: size, durableSeen: make(map[uint64]struct{}), restartLoss: loss,
	}
	sequencer.next.Store(previousHigh)
	sequencer.reserved.Store(state.ReservedThrough)
	sequencer.durable.Store(state.DurablySpooledThrough)
	producerSequencers.Store(state.ProducerID, sequencer)
	return sequencer, nil
}

func (sequencer *ProducerSequencer) ProducerID() string { return sequencer.producerID }

func (sequencer *ProducerSequencer) ReservedHighWatermark() uint64 {
	return sequencer.reserved.Load()
}

func (sequencer *ProducerSequencer) DurablySpooledHighWatermark() uint64 {
	return sequencer.durable.Load()
}

func (sequencer *ProducerSequencer) RestartPotentialLoss() *SequenceGap {
	if sequencer.restartLoss == nil {
		return nil
	}
	result := *sequencer.restartLoss
	return &result
}

// NextSequence performs no I/O; zero means the background must extend the lease.
func (sequencer *ProducerSequencer) NextSequence() uint64 {
	for {
		current := sequencer.next.Load()
		if current >= sequencer.reserved.Load() {
			return 0
		}
		if sequencer.next.CompareAndSwap(current, current+1) {
			return current + 1
		}
	}
}

// ExtendLease durably makes another range available to request goroutines.
func (sequencer *ProducerSequencer) ExtendLease() error {
	sequencer.leaseMu.Lock()
	defer sequencer.leaseMu.Unlock()
	return sequencer.extendLeaseLocked()
}

// RelayLease atomically claims one durable range, reserving another if needed.
func (sequencer *ProducerSequencer) RelayLease() (RelaySequenceLease, error) {
	sequencer.leaseMu.Lock()
	defer sequencer.leaseMu.Unlock()
	for {
		current, high := sequencer.next.Load(), sequencer.reserved.Load()
		if current < high && sequencer.next.CompareAndSwap(current, high) {
			return RelaySequenceLease{ProducerID: sequencer.producerID, Start: current + 1, End: high}, nil
		}
		if current >= high {
			if err := sequencer.extendLeaseLocked(); err != nil {
				return RelaySequenceLease{}, err
			}
		}
	}
}

func (sequencer *ProducerSequencer) extendLeaseLocked() error {
	lock, err := acquireProducerStateLock(sequencer.statePath)
	if err != nil {
		return err
	}
	defer lock.Release()
	state, err := loadProducerState(sequencer.statePath)
	if err != nil {
		return err
	}
	if state.ProducerID != sequencer.producerID {
		return fmt.Errorf("producer identity changed while extending lease")
	}
	localHigh := sequencer.reserved.Load()
	if state.ReservedThrough > localHigh && sequencer.next.Load() < localHigh {
		return fmt.Errorf("cannot extend interleaved producer lease before exhaustion")
	}
	previousHigh := state.ReservedThrough
	if err := reserveProducerState(sequencer.statePath, &state, sequencer.leaseSize); err != nil {
		return err
	}
	if previousHigh > localHigh {
		sequencer.next.Store(previousHigh)
	}
	sequencer.reserved.Store(state.ReservedThrough)
	return nil
}

// MarkDurablySpooled advances only after the capture WAL fsync succeeds.
func (sequencer *ProducerSequencer) MarkDurablySpooled(sequence uint64) error {
	sequencer.leaseMu.Lock()
	defer sequencer.leaseMu.Unlock()
	lock, err := acquireProducerStateLock(sequencer.statePath)
	if err != nil {
		return err
	}
	defer lock.Release()
	state, err := loadProducerState(sequencer.statePath)
	if err != nil {
		return err
	}
	if state.ProducerID != sequencer.producerID || sequence == 0 || sequence > state.ReservedThrough {
		return fmt.Errorf("invalid producer durable sequence %d", sequence)
	}
	if sequence <= state.DurablySpooledThrough {
		sequencer.durable.Store(state.DurablySpooledThrough)
		sequencer.pruneDurableSeen(state.DurablySpooledThrough)
		return nil
	}
	if sequence-state.DurablySpooledThrough > maxOutOfOrderDurable {
		return fmt.Errorf("%w: sequence=%d watermark=%d", ErrDurableSequenceWindowExceeded,
			sequence, state.DurablySpooledThrough)
	}
	sequencer.durableSeen[sequence] = struct{}{}
	high, advanced := sequencer.pendingDurableHigh(state)
	if !advanced {
		return nil
	}
	state.DurablySpooledThrough = high
	data, err := json.Marshal(state)
	if err == nil {
		err = writeProducerState(sequencer.statePath, data)
	}
	if err == nil {
		sequencer.durable.Store(high)
		sequencer.pruneDurableSeen(high)
	}
	return err
}

func (sequencer *ProducerSequencer) pendingDurableHigh(state producerState) (uint64, bool) {
	start := state.DurablySpooledThrough
	high := start
	for high < state.ReservedThrough {
		if _, exists := sequencer.durableSeen[high+1]; !exists {
			break
		}
		high++
	}
	return high, high > start
}

func (sequencer *ProducerSequencer) pruneDurableSeen(high uint64) {
	for sequence := range sequencer.durableSeen {
		if sequence <= high {
			delete(sequencer.durableSeen, sequence)
		}
	}
}

func potentialRestartLoss(name string, state producerState) *SequenceGap {
	if state.ReservedThrough <= state.DurablySpooledThrough {
		return nil
	}
	return &SequenceGap{
		ProducerID: state.ProducerID, SourceID: name,
		SequenceStart: state.DurablySpooledThrough + 1, SequenceEnd: state.ReservedThrough,
		Recoverable: false, Reason: "potential-crash-loss", Exact: false,
	}
}

func markEnvelopeDurablySpooled(envelope CaptureEnvelope) error {
	value, exists := producerSequencers.Load(envelope.ProducerID)
	if !exists {
		return nil
	}
	return value.(*ProducerSequencer).MarkDurablySpooled(envelope.Sequence)
}

func NewEnvelopeID() string { return uuid.NewString() }
