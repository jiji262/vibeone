package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
	"cursor/internal/usage/store"
)

type retryingDiagnosticGapRecorder struct {
	next     realtime.DiagnosticGapRecorder
	failures int
}

func (recorder *retryingDiagnosticGapRecorder) RecordDiagnosticGap(ctx context.Context, gap usage.DataGap) error {
	if recorder.failures > 0 {
		recorder.failures--
		return errors.New("transient diagnostic persistence")
	}
	return recorder.next.RecordDiagnosticGap(ctx, gap)
}

func TestCaptureGapSpoolReplayPersistsHealthBeforeAck(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx := context.Background()
	sink, err := NewCaptureGapSink(func() (RelayDurableSpool, error) { return realtime.OpenCaptureSpool() })
	if err != nil {
		t.Fatal(err)
	}
	sequenceGap := realtime.SequenceGap{ProducerID: "relay-producer", SourceID: usage.SourceRelay,
		SequenceStart: 7, SequenceEnd: 9, From: time.Now().UTC().Add(-time.Second), To: time.Now().UTC(),
		Reason: "capture_gap", Exact: true}
	if err := sink.RecordSequenceGap(ctx, sequenceGap); err != nil {
		t.Fatal(err)
	}
	spool, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer spool.Close()
	envelope := readDiagnosticEnvelope(t, spool)
	database, err := store.Open(ctx, filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	recorder := &retryingDiagnosticGapRecorder{next: database, failures: 1}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{Ingest: database, Evidence: runtimeEvidenceStub{},
		DiagnosticGaps: recorder, Health: health})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(ctx, spool); err == nil {
		t.Fatal("diagnostic persistence failure did not keep replay pending")
	}
	if pending, err := spool.PendingCount(); err != nil || pending != 1 {
		t.Fatalf("failed diagnostic pending = %d, error=%v", pending, err)
	}
	if err := hook.drain(ctx, spool); err != nil {
		t.Fatal(err)
	}
	if pending, err := spool.PendingCount(); err != nil || pending != 0 {
		t.Fatalf("committed diagnostic pending = %d, error=%v", pending, err)
	}
	healthView, err := database.GetHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(healthView.Gaps) != 1 || healthView.Gaps[0].ID != envelope.ID {
		t.Fatalf("persisted health gaps = %#v", healthView.Gaps)
	}
	projected := health.Project(usage.AgentHealth{})
	if projected.ProducerID != runtimeDiagnosticProducer || projected.PersistedSequence != int64(envelope.Sequence) {
		t.Fatalf("runtime health = %#v", projected)
	}
}

type diagnosticEnvelopeIdentity struct {
	ID       string `json:"id"`
	Sequence uint64 `json:"-"`
}

func readDiagnosticEnvelope(t *testing.T, spool *realtime.CaptureSpool) diagnosticEnvelopeIdentity {
	t.Helper()
	var result diagnosticEnvelopeIdentity
	if err := spool.Replay(context.Background(), func(_ context.Context, envelope realtime.CaptureEnvelope) error {
		var gap usage.DataGap
		if err := json.Unmarshal(envelope.Payload, &gap); err != nil {
			return err
		}
		result = diagnosticEnvelopeIdentity{ID: gap.ID, Sequence: envelope.Sequence}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if result.ID == "" {
		t.Fatal("capture spool did not contain diagnostic gap")
	}
	return result
}
