package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

type diagnosticGapRecorderStub struct {
	mu       sync.Mutex
	gaps     []usage.DataGap
	failures int
	err      error
}

func (recorder *diagnosticGapRecorderStub) RecordDiagnosticGap(_ context.Context, gap usage.DataGap) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.failures > 0 {
		recorder.failures--
		return recorder.err
	}
	recorder.gaps = append(recorder.gaps, gap)
	return nil
}

func TestAdapterPersistsDiagnosticGapWithoutFactsOrEvidence(t *testing.T) {
	gap, envelope := testDiagnosticGapEnvelope(t)
	recorder := &diagnosticGapRecorderStub{}
	client := &recordingIngestClient{}
	evidence := &recordingEvidenceStore{}
	adapter := NewAdapterWithConfig(AdapterConfig{Ingest: client, Evidence: evidence, DiagnosticGaps: recorder})
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(recorder.gaps) != 1 || recorder.gaps[0] != gap {
		t.Fatalf("recorded gaps = %#v", recorder.gaps)
	}
	if len(client.batches) != 0 || len(evidence.evidence) != 0 {
		t.Fatalf("diagnostic produced normal persistence: batches=%d evidence=%d", len(client.batches), len(evidence.evidence))
	}
	batch, err := MapEnvelope(envelope)
	if err != nil || len(batch.Events) != 0 || len(batch.Observations) != 0 || len(batch.Artifacts) != 0 {
		t.Fatalf("pure diagnostic mapping = %#v, error=%v", batch, err)
	}
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(recorder.gaps) != 1 {
		t.Fatalf("diagnostic replay calls = %d, want 1", len(recorder.gaps))
	}
}

func TestAdapterDiagnosticGapFailureRetriesWithoutLeakingPayload(t *testing.T) {
	_, envelope := testDiagnosticGapEnvelope(t)
	secret := "diagnostic-secret-token"
	envelope.Payload = append(envelope.Payload, []byte(secret)...)
	recorder := &diagnosticGapRecorderStub{failures: 1, err: errors.New(secret)}
	adapter := NewAdapterWithConfig(AdapterConfig{DiagnosticGaps: recorder})
	if err := adapter.Ingest(context.Background(), envelope); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("malformed diagnostic error = %v", err)
	}
	if len(recorder.gaps) != 0 {
		t.Fatalf("malformed payload reached recorder: %#v", recorder.gaps)
	}
}

func TestAdapterDiagnosticGapPersistenceFailureRemainsRetryable(t *testing.T) {
	gap, envelope := testDiagnosticGapEnvelope(t)
	secret := "database-secret"
	recorder := &diagnosticGapRecorderStub{failures: 1, err: errors.New(secret)}
	adapter := NewAdapterWithConfig(AdapterConfig{DiagnosticGaps: recorder})
	if err := adapter.Ingest(context.Background(), envelope); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("persistence error = %v", err)
	}
	if err := adapter.Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if len(recorder.gaps) != 1 || recorder.gaps[0] != gap {
		t.Fatalf("retried diagnostic gaps = %#v", recorder.gaps)
	}
}

func testDiagnosticGapEnvelope(t *testing.T) (usage.DataGap, CaptureEnvelope) {
	t.Helper()
	at := time.Date(2026, 8, 11, 12, 30, 0, 123000000, time.UTC)
	gap := usage.DataGap{ID: "runtime-gap-0123456789abcdef", SourceID: "relay", ProducerID: "relay-worker",
		SequenceStart: 4, SequenceEnd: 8, Recoverable: false, Action: "review_local_usage_diagnostics",
		From: at.Add(-time.Second), To: at, Reason: "capture_gap", RecordedAt: at}
	payload, err := json.Marshal(gap)
	if err != nil {
		t.Fatal(err)
	}
	return gap, CaptureEnvelope{EnvelopeID: "diagnostic-" + gap.ID, ProducerID: runtimeDiagnosticProducer,
		Sequence: 1, Source: runtimeDiagnosticSource, Kind: runtimeDiagnosticKind,
		OccurredAt: at, Payload: payload, ContentType: diagnosticGapContentType}
}
