package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
)

type diagnosticGapRecorder struct {
	gaps     []usage.DataGap
	deadline time.Time
}

func (recorder *diagnosticGapRecorder) RecordDiagnosticGap(ctx context.Context, gap usage.DataGap) error {
	recorder.gaps = append(recorder.gaps, gap)
	recorder.deadline, _ = ctx.Deadline()
	return nil
}

func TestPersistentFanoutDiagnosticsSanitizesAndUsesStableID(t *testing.T) {
	recorder := &diagnosticGapRecorder{}
	sink, err := NewPersistentFanoutDiagnosticSink(recorder)
	if err != nil {
		t.Fatal(err)
	}
	diagnostic := otel.FanoutDiagnostic{
		Code:          otel.FanoutEnqueueFailedAfterCapture,
		FanoutID:      "https://secret.example/PAYLOAD?token=TOKEN",
		DestinationID: "Authorization: Bearer TOKEN",
		Signal:        "metrics", Protocol: "http",
		OccurredAt: time.Date(2026, 8, 11, 2, 3, 4, 5678, time.FixedZone("private", 8*60*60)),
	}
	if err := sink.RecordFanoutDiagnostic(context.Background(), diagnostic); err != nil {
		t.Fatal(err)
	}
	first := recorder.gaps[0]
	diagnostic.OccurredAt = diagnostic.OccurredAt.Add(time.Minute)
	if err := sink.RecordFanoutDiagnostic(context.Background(), diagnostic); err != nil {
		t.Fatal(err)
	}
	if recorder.gaps[1].ID != first.ID {
		t.Fatalf("dedupe IDs differ: %q != %q", recorder.gaps[1].ID, first.ID)
	}
	persisted := strings.Join([]string{first.ID, first.SourceID, first.ProducerID, first.Action, first.Reason}, " ")
	for _, secret := range []string{"secret.example", "PAYLOAD", "TOKEN", "Authorization", "Bearer"} {
		if strings.Contains(persisted, secret) {
			t.Fatalf("persisted diagnostic contains %q: %q", secret, persisted)
		}
	}
	if first.From.Location() != time.UTC || first.RecordedAt != first.From || first.To != first.From {
		t.Fatalf("timestamps are not one normalized event instant: %#v", first)
	}
}

func TestPersistentFanoutDiagnosticsBoundsWriteToFiveSeconds(t *testing.T) {
	recorder := &diagnosticGapRecorder{}
	sink, _ := NewPersistentFanoutDiagnosticSink(recorder)
	started := time.Now()
	if err := sink.RecordFanoutDiagnostic(context.Background(), otel.FanoutDiagnostic{OccurredAt: started}); err != nil {
		t.Fatal(err)
	}
	remaining := time.Until(recorder.deadline)
	if remaining <= 0 || remaining > 5*time.Second || remaining < 4*time.Second {
		t.Fatalf("write deadline remaining = %v, want approximately 5s", remaining)
	}
}

func TestPersistentFanoutDiagnosticsRequiresStore(t *testing.T) {
	if sink, err := NewPersistentFanoutDiagnosticSink(nil); err == nil || sink != nil {
		t.Fatalf("NewPersistentFanoutDiagnosticSink(nil) = %#v, %v", sink, err)
	}
}
