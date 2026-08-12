package realtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

const DefaultRelayQueueCapacity = 1024
const maxGapMergeAttempts = 4

var ErrRelayQueueClosed = errors.New("relay queue closed")

type gapNode struct {
	gap    SequenceGap
	next   atomic.Pointer[gapNode]
	linked atomic.Bool
}

// RelayQueue is a bounded memory-only handoff from Relay to capture workers.
type RelayQueue struct {
	pending chan CaptureEnvelope
	slots   chan struct{}
	closed  chan struct{}
	readyCh chan struct{}
	gaps    atomic.Pointer[gapNode]
	ready   atomic.Bool
	stopped atomic.Bool
	count   atomic.Int64
	mu      sync.Mutex
	flight  []CaptureEnvelope
	gapMu   sync.Mutex
	gapBase []SequenceGap
}

// NewRelayQueue creates the default 1024-slot queue, or a test-sized queue.
func NewRelayQueue(capacity ...int) *RelayQueue {
	size := DefaultRelayQueueCapacity
	if len(capacity) != 0 && capacity[0] > 0 {
		size = capacity[0]
	}
	queue := &RelayQueue{pending: make(chan CaptureEnvelope, size), slots: make(chan struct{}, size),
		closed: make(chan struct{}), readyCh: make(chan struct{}, 1)}
	for range size {
		queue.slots <- struct{}{}
	}
	queue.ready.Store(true)
	return queue
}

// Ready reports whether the queue was initialized by NewRelayQueue.
func (queue *RelayQueue) Ready() bool {
	return queue != nil && queue.ready.Load() && queue.pending != nil && queue.slots != nil && queue.closed != nil && queue.readyCh != nil
}

// Close rejects future submissions and lets a worker drain accepted envelopes.
func (queue *RelayQueue) Close() {
	if !queue.Ready() {
		return
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped.CompareAndSwap(false, true) {
		close(queue.closed)
	}
}

// PendingCount returns accepted envelopes that have not reached a terminal outcome.
func (queue *RelayQueue) PendingCount() int64 {
	if !queue.Ready() {
		return 0
	}
	return queue.count.Load()
}

// TrySubmit never waits and never performs filesystem or network work.
func (queue *RelayQueue) TrySubmit(envelope CaptureEnvelope) bool {
	return queue.TrySubmitFactory(envelope, func() CaptureEnvelope { return NewOwnedEnvelope(envelope) })
}

// TrySubmitFactory reserves capacity before invoking one ownership-transfer builder.
func (queue *RelayQueue) TrySubmitFactory(metadata CaptureEnvelope, build func() CaptureEnvelope) (accepted bool) {
	if !queue.Ready() {
		return false
	}
	if !validCaptureMetadata(metadata) {
		queue.recordGap(metadata, "capture_envelope_invalid")
		return false
	}
	if queue.stopped.Load() {
		queue.recordGap(metadata, "relay_queue_closed")
		return false
	}
	select {
	case <-queue.slots:
	default:
		queue.recordGap(metadata, "relay_queue_full")
		return false
	}
	reserved := true
	defer func() {
		if recover() != nil {
			if reserved {
				queue.releaseSlot()
			}
			queue.recordGap(metadata, "capture_envelope_build_failed")
			accepted = false
		}
	}()
	envelope := build()
	if !validCaptureMetadata(envelope) || !sameCaptureIdentity(metadata, envelope) {
		queue.releaseSlot()
		reserved = false
		queue.recordGap(metadata, "capture_envelope_invalid")
		return false
	}
	if !queue.enqueue(envelope) {
		queue.releaseSlot()
		reserved = false
		queue.recordGap(metadata, "relay_queue_closed")
		return false
	}
	reserved = false
	return true
}

func (queue *RelayQueue) enqueue(envelope CaptureEnvelope) bool {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped.Load() {
		return false
	}
	queue.pending <- envelope
	queue.count.Add(1)
	select {
	case queue.readyCh <- struct{}{}:
	default:
	}
	return true
}

// Receive waits only on the background capture worker path.
func (queue *RelayQueue) Receive(ctx context.Context) (CaptureEnvelope, error) {
	for {
		if envelope, ok := queue.receiveAvailable(); ok {
			return envelope, nil
		}
		if queue.stopped.Load() {
			return CaptureEnvelope{}, ErrRelayQueueClosed
		}
		select {
		case <-queue.readyCh:
		case <-queue.closed:
		case <-ctx.Done():
			return CaptureEnvelope{}, ctx.Err()
		}
	}
}

func (queue *RelayQueue) receiveAvailable() (CaptureEnvelope, bool) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	select {
	case envelope := <-queue.pending:
		queue.flight = append(queue.flight, envelope)
		return envelope, true
	default:
		return CaptureEnvelope{}, false
	}
}

// Complete releases one envelope after durable persistence or an explicit gap.
func (queue *RelayQueue) Complete(envelope CaptureEnvelope) {
	if !queue.Ready() {
		return
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	for index, current := range queue.flight {
		if sameCaptureIdentity(current, envelope) {
			queue.flight = append(queue.flight[:index], queue.flight[index+1:]...)
			queue.count.Add(-1)
			queue.releaseSlot()
			return
		}
	}
}

// RecordPendingGaps records every accepted envelope that has not reached a terminal outcome.
func (queue *RelayQueue) RecordPendingGaps(reason string) {
	if !queue.Ready() {
		return
	}
	queue.mu.Lock()
	pending, flight := queue.takeRemainingLocked()
	queue.mu.Unlock()
	for _, envelope := range pending {
		queue.recordGapWithExact(envelope, reason, true)
	}
	for _, envelope := range flight {
		queue.recordGapWithExact(envelope, reason, false)
	}
}

func (queue *RelayQueue) takeRemainingLocked() (pending, flight []CaptureEnvelope) {
	pending = make([]CaptureEnvelope, 0, int(queue.count.Load()))
	for {
		select {
		case envelope := <-queue.pending:
			pending = append(pending, envelope)
		default:
			flight = queue.flight
			queue.flight = nil
			queue.count.Store(0)
			for range len(pending) + len(flight) {
				queue.releaseSlot()
			}
			return pending, flight
		}
	}
}
