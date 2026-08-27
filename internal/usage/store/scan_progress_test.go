package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestRecordScanProgressAppendsAPartialScanEvent(t *testing.T) {
	db := openTestStore(t)
	report := usage.CollectReport{SourceID: "claude-code", Status: usage.CollectStatusPartial,
		Discovered: 5893, Imported: 41, Deduplicated: 7, Skipped: 2}
	if err := db.RecordScanProgress(context.Background(), report); err != nil {
		t.Fatal(err)
	}
	var name, payload string
	err := db.db.QueryRow(`SELECT name, payload_json FROM usage_event_journal ORDER BY rowid DESC LIMIT 1`).
		Scan(&name, &payload)
	if err != nil {
		t.Fatal(err)
	}
	if name != "usage:scan-progress" {
		t.Fatalf("event name = %q", name)
	}
	for _, needle := range []string{`"discovered":5893`, `"imported":41`, `"sourceId":"claude-code"`} {
		if !strings.Contains(payload, needle) {
			t.Fatalf("payload %s missing %s", payload, needle)
		}
	}
}

func TestRecordCollectorOutcomeClosesThePersistedProgressSnapshot(t *testing.T) {
	db := openTestStore(t)
	ctx := context.Background()
	partial := usage.CollectReport{SourceID: usage.SourceCodex, Status: usage.CollectStatusPartial,
		Discovered: 100, CompletedCandidates: 40}
	if err := db.RecordScanProgress(ctx, partial); err != nil {
		t.Fatal(err)
	}
	if progress, err := scanProgressFrom(ctx, db.db); err != nil || len(progress) != 1 {
		t.Fatalf("partial progress = %#v, err=%v", progress, err)
	}

	at := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	complete := usage.CollectReport{ID: "scan-complete", SourceID: usage.SourceCodex,
		ProducerID: "usage-agent", Status: usage.CollectStatusComplete,
		Discovered: 100, CompletedCandidates: 100, StartedAt: at, FinishedAt: at.Add(time.Second)}
	health := usage.SourceHealth{ID: "codex-health", SourceID: usage.SourceCodex,
		ProducerID: "usage-agent", Status: usage.CollectStatusComplete,
		LastAttemptAt: at.Add(time.Second), LastSuccessAt: at.Add(time.Second)}
	if err := db.RecordCollectorOutcome(ctx, complete, health, nil); err != nil {
		t.Fatal(err)
	}
	if progress, err := scanProgressFrom(ctx, db.db); err != nil || len(progress) != 0 {
		t.Fatalf("completed progress = %#v, err=%v", progress, err)
	}
}
