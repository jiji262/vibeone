package runtime

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestRealtimeHookRunsIngestEnsureAckAndDoesNotBlockLaterCapture(t *testing.T) {
	trace := &ackGateTrace{}
	raw := runtimeEnvelope(3)
	raw.Source, raw.Kind = "claude_raw", "raw_body"
	spool := &selectiveCaptureSpool{records: []realtime.CaptureEnvelope{
		otelRuntimeEnvelope(1), runtimeEnvelope(2), raw,
	}, trace: trace}
	gate := &captureAckGateStub{trace: trace, pendingSequence: 1}
	ingest := &runtimeIngestStub{onIngest: trace.recordIngest}
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: ingest, Evidence: runtimeEvidenceStub{}, Outbox: gate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	want := []string{"ingest:1", "ensure:1", "ingest:2", "ensure:2", "ack:2",
		"ingest:3", "ensure:3", "ack:3"}
	if got := trace.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("operation order = %#v, want %#v", got, want)
	}
	if pending := spool.snapshot(); len(pending) != 1 || pending[0].Sequence != 1 {
		t.Fatalf("pending captures = %#v", pending)
	}
}

func TestRealtimeHookAcksTerminalOnlyAfterDiagnosticCommit(t *testing.T) {
	diagnostics := &outboxDiagnosticStub{failures: 1, err: errors.New("disk unavailable")}
	registry := NewOutboxRegistry(OutboxRegistryConfig{Diagnostics: diagnostics})
	if _, err := registry.Register(&outboxPlannerStub{err: otel.ErrFanoutCaptureInvalid}); err != nil {
		t.Fatal(err)
	}
	spool := &selectiveCaptureSpool{records: []realtime.CaptureEnvelope{otelRuntimeEnvelope(3)}}
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Outbox: registry,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	if len(spool.snapshot()) != 1 || spool.acks != 0 {
		t.Fatalf("terminal capture acked before diagnostic: pending=%d acks=%d", len(spool.snapshot()), spool.acks)
	}
	if err := hook.drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
	if len(spool.snapshot()) != 0 || spool.acks != 1 {
		t.Fatalf("terminal capture not acked after diagnostic: pending=%d acks=%d", len(spool.snapshot()), spool.acks)
	}
}

type captureAckGateStub struct {
	trace           *ackGateTrace
	pendingSequence uint64
}

func (gate *captureAckGateStub) EnsureBeforeAck(_ context.Context, envelope realtime.CaptureEnvelope) (bool, error) {
	gate.trace.record("ensure", envelope.Sequence)
	if envelope.Sequence == gate.pendingSequence {
		return false, ErrOutboxPlannerUnavailable
	}
	return true, nil
}

type selectiveCaptureSpool struct {
	mu      sync.Mutex
	records []realtime.CaptureEnvelope
	trace   *ackGateTrace
	acks    int
}

func (spool *selectiveCaptureSpool) Replay(
	ctx context.Context,
	consume func(context.Context, realtime.CaptureEnvelope) error,
) error {
	for _, envelope := range spool.snapshot() {
		if err := consume(ctx, envelope); err != nil {
			return err
		}
	}
	return nil
}

func (spool *selectiveCaptureSpool) AckEnvelope(envelope realtime.CaptureEnvelope) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.trace != nil {
		spool.trace.record("ack", envelope.Sequence)
	}
	for index, record := range spool.records {
		if sameCaptureRecord(record, envelope) {
			spool.records = append(spool.records[:index], spool.records[index+1:]...)
			spool.acks++
			return nil
		}
	}
	return realtime.ErrRecordNotFound
}

func sameCaptureRecord(left, right realtime.CaptureEnvelope) bool {
	return left.ProducerID == right.ProducerID && left.Sequence == right.Sequence &&
		left.EnvelopeID == right.EnvelopeID
}

func (spool *selectiveCaptureSpool) Close() error { return nil }

func (spool *selectiveCaptureSpool) snapshot() []realtime.CaptureEnvelope {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return append([]realtime.CaptureEnvelope(nil), spool.records...)
}

type ackGateTrace struct {
	mu    sync.Mutex
	items []string
}

func (trace *ackGateTrace) record(stage string, sequence uint64) {
	trace.mu.Lock()
	trace.items = append(trace.items, fmt.Sprintf("%s:%d", stage, sequence))
	trace.mu.Unlock()
}

func (trace *ackGateTrace) recordIngest(batch usage.IngestBatch) {
	if len(batch.Events) != 0 {
		trace.record("ingest", uint64(batch.Events[0].Sequence))
	}
}

func (trace *ackGateTrace) snapshot() []string {
	trace.mu.Lock()
	defer trace.mu.Unlock()
	return append([]string(nil), trace.items...)
}
