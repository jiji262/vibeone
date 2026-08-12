package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestCaptureFsyncCrashRecoversOutboxBeforeAck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	envelope := bindRecoverySnapshot(t, otelRuntimeEnvelope(11))
	capture, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := capture.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}

	capture, err = realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	fanout, err := realtime.OpenFanoutSpool()
	if err != nil {
		t.Fatal(err)
	}
	registry := registryWithRecoveryPlanner(t, fanout)
	drainCapturedOnce(t, capture, registry)
	assertCapturePending(t, capture, 0)
	assertFanoutPending(t, fanout, 1)
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fanout.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOutboxFsyncAckCrashReplaysSameRecordIdempotently(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	envelope := bindRecoverySnapshot(t, otelRuntimeEnvelope(12))
	capture, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	fanout, err := realtime.OpenFanoutSpool()
	if err != nil {
		t.Fatal(err)
	}
	if err := capture.SubmitDurable(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	planner := recoveryPlanner(t, fanout)
	if _, err := planner.EnsureEnvelope(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	assertCapturePending(t, capture, 1)
	assertFanoutPending(t, fanout, 1)
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fanout.Close(); err != nil {
		t.Fatal(err)
	}

	capture, err = realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	fanout, err = realtime.OpenFanoutSpool()
	if err != nil {
		t.Fatal(err)
	}
	registry := registryWithRecoveryPlanner(t, fanout)
	drainCapturedOnce(t, capture, registry)
	assertCapturePending(t, capture, 0)
	assertFanoutPending(t, fanout, 1)
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fanout.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledOTelCaptureSurvivesWhileRelayAndRawContinueThenRegisterRecovers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	capture, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatal(err)
	}
	otelCapture := bindRecoverySnapshot(t, otelRuntimeEnvelope(21))
	relayCapture := runtimeEnvelope(22)
	rawCapture := runtimeEnvelope(23)
	rawCapture.Source, rawCapture.Kind = "claude_raw", "raw_body"
	for _, envelope := range []realtime.CaptureEnvelope{otelCapture, relayCapture, rawCapture} {
		if err := capture.SubmitDurable(context.Background(), envelope); err != nil {
			t.Fatal(err)
		}
	}
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Outbox: registry,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(context.Background(), capture); err != nil {
		t.Fatal(err)
	}
	assertCapturePending(t, capture, 1)
	assertOnlyCapturePending(t, capture, otelCapture)

	fanout, err := realtime.OpenFanoutSpool()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register(recoveryPlanner(t, fanout)); err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(context.Background(), capture); err != nil {
		t.Fatal(err)
	}
	assertCapturePending(t, capture, 0)
	assertFanoutPending(t, fanout, 1)
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fanout.Close(); err != nil {
		t.Fatal(err)
	}
}

func registryWithRecoveryPlanner(t *testing.T, spool *realtime.FanoutSpool) *OutboxRegistry {
	t.Helper()
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	if _, err := registry.Register(recoveryPlanner(t, spool)); err != nil {
		t.Fatal(err)
	}
	return registry
}

func recoveryPlanner(t *testing.T, spool *realtime.FanoutSpool) *otel.FanoutPlanner {
	t.Helper()
	destination, err := otel.NewDestination(otel.DestinationConfig{
		Protocol: "http", Endpoint: "https://collector.example/v1/logs",
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := otel.NewOriginalExporterSnapshot(destination, nil)
	if err != nil {
		t.Fatal(err)
	}
	return otel.NewFanoutPlanner(snapshot, spool, otel.FanoutPlannerOptions{})
}

func bindRecoverySnapshot(t *testing.T, envelope realtime.CaptureEnvelope) realtime.CaptureEnvelope {
	t.Helper()
	envelope.Attributes = map[string]string{
		otel.FanoutSnapshotAttribute: recoveryPlanner(t, nil).SnapshotID(),
	}
	return envelope
}

func drainCapturedOnce(t *testing.T, spool CaptureReplaySpool, registry *OutboxRegistry) {
	t.Helper()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Outbox: registry,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.drain(context.Background(), spool); err != nil {
		t.Fatal(err)
	}
}

func assertCapturePending(t *testing.T, spool *realtime.CaptureSpool, want int64) {
	t.Helper()
	got, err := spool.PendingCount()
	if err != nil || got != want {
		t.Fatalf("pending capture = %d, error=%v, want %d", got, err, want)
	}
}

func assertOnlyCapturePending(t *testing.T, spool *realtime.CaptureSpool, want realtime.CaptureEnvelope) {
	t.Helper()
	var records []realtime.CaptureEnvelope
	err := spool.Replay(context.Background(), func(_ context.Context, envelope realtime.CaptureEnvelope) error {
		records = append(records, envelope)
		return nil
	})
	if err != nil || len(records) != 1 || !sameCaptureRecord(records[0], want) {
		t.Fatalf("remaining capture = %#v, error=%v, want identity %#v", records, err, want)
	}
}

func assertFanoutPending(t *testing.T, spool *realtime.FanoutSpool, want int64) {
	t.Helper()
	got, err := spool.PendingCount()
	if err != nil || got != want {
		t.Fatalf("pending fanout = %d, error=%v, want %d", got, err, want)
	}
}
