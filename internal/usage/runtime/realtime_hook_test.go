package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func TestRealtimeHookCommitsBeforeIdempotentAck(t *testing.T) {
	envelope := runtimeEnvelope(7)
	spool := &captureSpoolStub{records: []realtime.CaptureEnvelope{envelope}, ackErr: realtime.ErrRecordNotFound}
	ingest := &runtimeIngestStub{committed: make(chan struct{}, 1), onCommit: spool.markCommitted}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: ingest, OpenSpool: func() (CaptureReplaySpool, error) { return spool, nil },
		Evidence: runtimeEvidenceStub{}, Health: health, RetryInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := hook.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ingest.committed:
	case <-time.After(time.Second):
		t.Fatal("realtime hook did not ingest replayed capture")
	}
	shutdownHook(t, hook)
	if spool.ackBeforeCommit {
		t.Fatal("capture was acknowledged before ingest committed")
	}
	if spool.acks != 1 {
		t.Fatalf("ack calls = %d, want 1", spool.acks)
	}
	projected := health.Project(usage.AgentHealth{ID: "agent"})
	if projected.PersistedSequence != 7 || projected.CaptureBacklog != 0 || projected.ProducerID != envelope.ProducerID {
		t.Fatalf("projected health = %#v", projected)
	}
}

func TestRealtimeHookRetriesWithoutLeakingDependencyError(t *testing.T) {
	secret := "Authorization: secret-token"
	spool := &captureSpoolStub{records: []realtime.CaptureEnvelope{runtimeEnvelope(2)}}
	ingest := &runtimeIngestStub{failures: 1, err: errors.New(secret), committed: make(chan struct{}, 1)}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: ingest, OpenSpool: func() (CaptureReplaySpool, error) { return spool, nil },
		Evidence: runtimeEvidenceStub{}, Health: health, RetryInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ingest.committed:
	case <-time.After(time.Second):
		t.Fatal("realtime replay was not retried")
	}
	shutdownHook(t, hook)
	got := health.Project(usage.AgentHealth{})
	if got.LastError == secret {
		t.Fatalf("health error was not sanitized: %q", got.LastError)
	}
	if ingest.calls < 2 {
		t.Fatalf("ingest calls = %d, want retry", ingest.calls)
	}
}

func TestRealtimeHookRejectsMissingEvidenceStore(t *testing.T) {
	if hook, err := NewRealtimeHook(RealtimeHookConfig{Ingest: &runtimeIngestStub{}}); err == nil || hook != nil {
		t.Fatalf("NewRealtimeHook() = %#v, %v", hook, err)
	}
}

func TestRealtimeHookReturnsSpoolCloseFailure(t *testing.T) {
	sentinel := errors.New("close failed")
	spool := &captureSpoolStub{closeErr: sentinel}
	hook, err := NewRealtimeHook(RealtimeHookConfig{Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{},
		OpenSpool: func() (CaptureReplaySpool, error) { return spool, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := hook.Shutdown(ctx); !errors.Is(err, sentinel) {
		t.Fatalf("Shutdown() error = %v", err)
	}
}

func TestRealtimeHookShutdownClosesOutboxRegistry(t *testing.T) {
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	spool := &captureSpoolStub{}
	hook, err := NewRealtimeHook(RealtimeHookConfig{Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{},
		Outbox: registry, OpenSpool: func() (CaptureReplaySpool, error) { return spool, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	shutdownHook(t, hook)
	ready, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(90, "snapshot-after-shutdown"))
	if ready || !errors.Is(err, ErrOutboxRegistryClosed) {
		t.Fatalf("closed registry EnsureBeforeAck() = %t, %v", ready, err)
	}
}

func TestPrepareRelayRealtimeReturnsLeaseQueueAndWorkerHook(t *testing.T) {
	sequencer := &relaySequencerStub{lease: realtime.RelaySequenceLease{ProducerID: "relay-p", Start: 10, End: 20}}
	spool := &durableSpoolStub{submitted: make(chan realtime.CaptureEnvelope, 1)}
	components, err := PrepareRelayRealtime(RelayRealtimeConfig{
		OpenSequencer: func(string) (RelaySequencer, error) { return sequencer, nil },
		OpenSpool:     func() (RelayDurableSpool, error) { return spool, nil }, QueueCapacity: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !components.Queue.Ready() || components.Lease != sequencer.lease || components.Hook == nil {
		t.Fatalf("relay components = %#v", components)
	}
	if err := components.Hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	envelope := runtimeEnvelope(10)
	envelope.ProducerID = components.Lease.ProducerID
	if !components.Queue.TrySubmit(envelope) {
		t.Fatal("relay queue rejected valid envelope")
	}
	select {
	case got := <-spool.submitted:
		if got.Sequence != envelope.Sequence {
			t.Fatalf("submitted sequence = %d", got.Sequence)
		}
	case <-time.After(time.Second):
		t.Fatal("relay worker did not persist queued envelope")
	}
	shutdownHook(t, components.Hook)
}

func runtimeEnvelope(sequence uint64) realtime.CaptureEnvelope {
	return realtime.CaptureEnvelope{EnvelopeID: "env", ProducerID: "producer", Sequence: sequence,
		Source: "relay", Kind: "response", OccurredAt: time.Now().UTC()}
}

func shutdownHook(t *testing.T, hook interface{ Shutdown(context.Context) error }) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := hook.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

type captureSpoolStub struct {
	mu              sync.Mutex
	records         []realtime.CaptureEnvelope
	ackErr          error
	acks            int
	committed       bool
	ackBeforeCommit bool
	closeErr        error
}

func (spool *captureSpoolStub) Replay(ctx context.Context, consume func(context.Context, realtime.CaptureEnvelope) error) error {
	spool.mu.Lock()
	records := append([]realtime.CaptureEnvelope(nil), spool.records...)
	spool.mu.Unlock()
	for _, record := range records {
		if err := consume(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (spool *captureSpoolStub) AckEnvelope(realtime.CaptureEnvelope) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	spool.acks++
	spool.ackBeforeCommit = !spool.committed
	spool.records = nil
	return spool.ackErr
}

func (spool *captureSpoolStub) Close() error { return spool.closeErr }
func (spool *captureSpoolStub) markCommitted() {
	spool.mu.Lock()
	spool.committed = true
	spool.mu.Unlock()
}

type runtimeIngestStub struct {
	mu        sync.Mutex
	calls     int
	failures  int
	err       error
	committed chan struct{}
	onCommit  func()
	onIngest  func(usage.IngestBatch)
}

type runtimeEvidenceStub struct{}

func (runtimeEvidenceStub) PutEvidence(context.Context, realtime.Evidence) (usage.Artifact, error) {
	return usage.Artifact{ID: usage.ComputeArtifactID(nil)}, nil
}

func (ingest *runtimeIngestStub) Ingest(_ context.Context, batch usage.IngestBatch) error {
	ingest.mu.Lock()
	defer ingest.mu.Unlock()
	ingest.calls++
	if ingest.failures > 0 {
		ingest.failures--
		return ingest.err
	}
	if ingest.onCommit != nil {
		ingest.onCommit()
	}
	if ingest.onIngest != nil {
		ingest.onIngest(batch)
	}
	select {
	case ingest.committed <- struct{}{}:
	default:
	}
	return nil
}

type relaySequencerStub struct{ lease realtime.RelaySequenceLease }

func (sequencer *relaySequencerStub) RelayLease() (realtime.RelaySequenceLease, error) {
	return sequencer.lease, nil
}

type durableSpoolStub struct{ submitted chan realtime.CaptureEnvelope }

func (spool *durableSpoolStub) SubmitDurable(_ context.Context, envelope realtime.CaptureEnvelope) error {
	spool.submitted <- envelope
	return nil
}

func (spool *durableSpoolStub) Close() error { return nil }
