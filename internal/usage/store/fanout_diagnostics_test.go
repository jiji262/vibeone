package store

import (
	"context"
	"strconv"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestRecordDiagnosticGapIsVisibleAndIdempotent(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 11, 2, 3, 4, 5000, time.UTC)
	gap := usage.DataGap{
		ID: "otel-fanout-stable", SourceID: "otel", ProducerID: "otel-receiver",
		Recoverable: false, Action: "verify the original exporter configuration",
		From: at, To: at, Reason: "original exporter fanout was not queued after local capture",
		RecordedAt: at,
	}
	for range 2 {
		if err := db.RecordDiagnosticGap(context.Background(), gap); err != nil {
			t.Fatal(err)
		}
	}
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(health.Gaps) != 1 || health.Gaps[0] != gap {
		t.Fatalf("health gaps = %#v, want %#v", health.Gaps, []usage.DataGap{gap})
	}
}

func TestRecordDiagnosticGapHonorsCanceledContext(t *testing.T) {
	db := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := db.RecordDiagnosticGap(ctx, usage.DataGap{ID: "canceled", SourceID: "otel"})
	if err == nil {
		t.Fatal("RecordDiagnosticGap canceled context returned nil")
	}
	if got := rowCount(t, db, "data_gaps"); got != 0 {
		t.Fatalf("data_gaps count = %d, want 0", got)
	}
}

func TestRecordDiagnosticGapPreservesExactness(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 11, 2, 3, 4, 0, time.UTC)
	for _, exact := range []bool{false, true} {
		gap := usage.DataGap{ID: "gap-exact-" + strconv.FormatBool(exact), SourceID: "relay",
			Exact: exact, From: at, To: at, Reason: "relay_queue_full", RecordedAt: at}
		if err := db.RecordDiagnosticGap(context.Background(), gap); err != nil {
			t.Fatal(err)
		}
	}
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	exactness := make(map[string]bool)
	for _, gap := range health.Gaps {
		if gap.ID == "gap-exact-false" || gap.ID == "gap-exact-true" {
			exactness[gap.ID] = gap.Exact
		}
	}
	if exactness["gap-exact-false"] || !exactness["gap-exact-true"] || len(exactness) != 2 {
		t.Fatalf("gap exactness = %#v", health.Gaps)
	}
}
