package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

func TestRelayShutdownDrainsAcceptedEnvelopesBeforeClosingSpool(t *testing.T) {
	spool := &recordingRelaySpool{}
	components := newRelayComponents(t, spool, 3)
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for sequence := uint64(10); sequence <= 12; sequence++ {
		envelope := runtimeEnvelope(sequence)
		envelope.ProducerID = components.Lease.ProducerID
		if !components.Queue.TrySubmit(envelope) {
			t.Fatalf("queue rejected sequence %d", sequence)
		}
	}
	shutdownHook(t, components.Hook)
	if got := spool.Sequences(); len(got) != 3 || got[0] != 10 || got[2] != 12 {
		t.Fatalf("durable sequences = %v, want 10..12", got)
	}
	if !spool.Closed() || components.Queue.PendingCount() != 0 {
		t.Fatalf("closed=%t pending=%d", spool.Closed(), components.Queue.PendingCount())
	}
}

func TestRelayShutdownDeadlineRecordsPendingAndInFlightGaps(t *testing.T) {
	spool := &blockingRelaySpool{entered: make(chan struct{})}
	components := newRelayComponents(t, spool, 2)
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for sequence := uint64(10); sequence <= 11; sequence++ {
		envelope := runtimeEnvelope(sequence)
		envelope.ProducerID = components.Lease.ProducerID
		if !components.Queue.TrySubmit(envelope) {
			t.Fatalf("queue rejected sequence %d", sequence)
		}
	}
	select {
	case <-spool.entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not start durable write")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := components.Hook.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() error = %v", err)
	}
	gaps := waitForRelayGaps(components.Queue)
	if !hasShutdownGap(gaps, 10, false) || !hasShutdownGap(gaps, 11, true) {
		t.Fatalf("shutdown gaps = %#v", gaps)
	}
}

func hasShutdownGap(gaps []realtime.SequenceGap, sequence uint64, exact bool) bool {
	for _, gap := range gaps {
		if gap.SequenceStart == sequence && gap.SequenceEnd == sequence && gap.Exact == exact {
			return true
		}
	}
	return false
}

func waitForRelayGaps(queue *realtime.RelayQueue) []realtime.SequenceGap {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		gaps := queue.IrrecoverableGaps()
		if len(gaps) != 0 {
			return gaps
		}
		time.Sleep(time.Millisecond)
	}
	return queue.IrrecoverableGaps()
}

func newRelayComponents(t *testing.T, spool RelayDurableSpool, capacity int) RelayRealtimeComponents {
	t.Helper()
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) {
			return &relaySequencerStub{lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 10, End: 20}}, nil
		},
		OpenSpool: func() (RelayDurableSpool, error) { return spool, nil }, QueueCapacity: capacity,
	})
	if err != nil {
		t.Fatal(err)
	}
	return components
}

type recordingRelaySpool struct {
	mu     sync.Mutex
	stored []uint64
	closed bool
}

func (spool *recordingRelaySpool) SubmitDurable(_ context.Context, envelope realtime.CaptureEnvelope) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.closed {
		return errors.New("write after close")
	}
	spool.stored = append(spool.stored, envelope.Sequence)
	return nil
}
func (spool *recordingRelaySpool) Close() error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	spool.closed = true
	return nil
}
func (spool *recordingRelaySpool) Sequences() []uint64 {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return append([]uint64(nil), spool.stored...)
}
func (spool *recordingRelaySpool) Closed() bool {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return spool.closed
}

type blockingRelaySpool struct{ entered chan struct{} }

func (spool *blockingRelaySpool) SubmitDurable(ctx context.Context, _ realtime.CaptureEnvelope) error {
	select {
	case <-spool.entered:
	default:
		close(spool.entered)
	}
	<-ctx.Done()
	return ctx.Err()
}
func (spool *blockingRelaySpool) Close() error { return nil }

func TestPrepareRelayRealtimePersistsRestartAndQueueGaps(t *testing.T) {
	gaps := &relayGapSinkStub{}
	sequencer := &restartRelaySequencer{relaySequencerStub: relaySequencerStub{
		lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 1, End: 10},
	}, restart: &realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 7, SequenceEnd: 10,
		Reason: "potential-crash-loss"}}
	spool := &recordingRelaySpool{}
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) { return sequencer, nil },
		OpenSpool:     func() (RelayDurableSpool, error) { return spool, nil }, QueueCapacity: 1, GapSink: gaps,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !components.Queue.TrySubmit(relayRuntimeEnvelope("relay-p", 1)) || components.Queue.TrySubmit(relayRuntimeEnvelope("relay-p", 2)) {
		t.Fatal("queue gap fixture was not created")
	}
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	shutdownHook(t, components.Hook)
	if !gaps.has("potential-crash-loss", 7) || !gaps.has("relay_queue_full", 2) {
		t.Fatalf("persisted gaps = %#v", gaps.snapshot())
	}
}

func relayRuntimeEnvelope(producer string, sequence uint64) realtime.CaptureEnvelope {
	envelope := runtimeEnvelope(sequence)
	envelope.ProducerID = producer
	return envelope
}

type restartRelaySequencer struct {
	relaySequencerStub
	restart *realtime.SequenceGap
}

func (sequencer *restartRelaySequencer) RestartPotentialLoss() *realtime.SequenceGap {
	return sequencer.restart
}

type relayGapSinkStub struct {
	mu   sync.Mutex
	gaps []realtime.SequenceGap
}

func (sink *relayGapSinkStub) RecordSequenceGap(_ context.Context, gap realtime.SequenceGap) error {
	sink.mu.Lock()
	sink.gaps = append(sink.gaps, gap)
	sink.mu.Unlock()
	return nil
}
func (sink *relayGapSinkStub) has(reason string, sequence uint64) bool {
	for _, gap := range sink.snapshot() {
		if gap.Reason == reason && gap.SequenceStart == sequence {
			return true
		}
	}
	return false
}
func (sink *relayGapSinkStub) snapshot() []realtime.SequenceGap {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]realtime.SequenceGap(nil), sink.gaps...)
}

func TestPrepareRelayRealtimeRetriesGapThroughCaptureSpool(t *testing.T) {
	store := &relayCaptureStore{}
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) {
			return &restartRelaySequencer{relaySequencerStub: relaySequencerStub{
				lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 1, End: 10},
			}, restart: &realtime.SequenceGap{ProducerID: "relay-p", SourceID: "relay", SequenceStart: 9, SequenceEnd: 10,
				Reason: "potential_crash_loss"}}, nil
		},
		OpenSpool: func() (RelayDurableSpool, error) { return &relayCaptureHandle{store: store}, nil },
		GapSink:   failingRelayGapSink{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if store.diagnosticCount() != 1 {
		t.Fatalf("restart diagnostic count = %d", store.diagnosticCount())
	}
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	shutdownHook(t, components.Hook)
}

type failingRelayGapSink struct{}

func (failingRelayGapSink) RecordSequenceGap(context.Context, realtime.SequenceGap) error {
	return errors.New("diagnostic store temporarily unavailable")
}

type relayCaptureStore struct {
	mu        sync.Mutex
	envelopes []realtime.CaptureEnvelope
}

func (store *relayCaptureStore) diagnosticCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	count := 0
	for _, envelope := range store.envelopes {
		if envelope.Kind == runtimeDiagnosticKind {
			count++
		}
	}
	return count
}

type relayCaptureHandle struct{ store *relayCaptureStore }

func (handle *relayCaptureHandle) SubmitDurable(_ context.Context, envelope realtime.CaptureEnvelope) error {
	handle.store.mu.Lock()
	handle.store.envelopes = append(handle.store.envelopes, envelope)
	handle.store.mu.Unlock()
	return nil
}
func (*relayCaptureHandle) Close() error { return nil }
