package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestLoadCheckpointReturnsPersistedCursor(t *testing.T) {
	store := openTestStore(t)
	want := usage.CollectorCheckpoint{
		CollectorID: usage.SourceClaude, Scope: "project", Cursor: "cursor",
		Path: "/tmp/history", Offset: 42, TailHash: "tail", UpdatedAt: time.Unix(100, 0),
	}
	if err := store.Ingest(context.Background(), usage.IngestBatch{
		Status: usage.CollectStatusComplete, Checkpoint: &want,
	}); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.LoadCheckpoint(context.Background(), want.CollectorID, want.Scope)
	if err != nil {
		t.Fatal(err)
	}
	if !found || got != want {
		t.Fatalf("checkpoint = %#v, %v; want %#v, true", got, found, want)
	}
	_, found, err = store.LoadCheckpoint(context.Background(), "missing", "")
	if err != nil || found {
		t.Fatalf("missing checkpoint found=%v err=%v", found, err)
	}
}

func TestIsTombstonedUsesCanonicalIdentity(t *testing.T) {
	store := openTestStore(t)
	_, err := store.db.Exec(`INSERT INTO tombstones
		(entity_type, canonical_id, source_tool, deleted_at) VALUES ('session', 'gone', 'codex', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	for identity, want := range map[string]bool{"gone": true, "present": false} {
		got, err := store.IsTombstoned(context.Background(), identity)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("IsTombstoned(%q) = %v, want %v", identity, got, want)
		}
	}
}

func TestRecordCollectorStateIsIdempotent(t *testing.T) {
	store := openTestStore(t)
	at := time.Date(2026, 8, 9, 4, 0, 0, 0, time.UTC)
	report := usage.CollectReport{ID: "scan-1", SourceID: usage.SourceCodex, ProducerID: "producer",
		Status: usage.CollectStatusComplete, SequenceStart: 1, SequenceEnd: 2, Discovered: 3,
		Imported: 2, Deduplicated: 1, Warnings: []string{"warning"}, StartedAt: at, FinishedAt: at.Add(time.Second)}
	health := usage.SourceHealth{ID: "health-1", SourceID: usage.SourceCodex, ProducerID: "producer",
		Status: usage.CollectStatusComplete, LastAttemptAt: at, LastSuccessAt: at,
		Discovered: 3, Imported: 2, Deduplicated: 1}
	gap := usage.DataGap{ID: "gap-1", SourceID: usage.SourceCodex, ProducerID: "producer",
		SequenceStart: 3, SequenceEnd: 4, From: at, To: at.Add(time.Minute),
		Reason: "partial line", Recoverable: true, Action: "retry", RecordedAt: at}
	for range 2 {
		if err := store.RecordCollectorOutcome(context.Background(), report, health, []usage.DataGap{gap}); err != nil {
			t.Fatal(err)
		}
	}
	for table, want := range map[string]int{"scan_runs": 1, "collector_health": 1, "data_gaps": 1} {
		if got := rowCount(t, store, table); got != want {
			t.Errorf("%s count = %d, want %d", table, got, want)
		}
	}
	var healthID, warningJSON, reason string
	if err := store.db.QueryRow("SELECT id FROM collector_health WHERE source_tool=?", usage.SourceCodex).Scan(&healthID); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow("SELECT warnings_json FROM scan_runs WHERE id='scan-1'").Scan(&warningJSON); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow("SELECT reason FROM data_gaps WHERE id='gap-1'").Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if healthID != "health-1" || warningJSON != `["warning"]` || reason != "partial line" {
		t.Fatalf("collector state lost fields: %q %q %q", healthID, warningJSON, reason)
	}
}

func TestRecordSourceHealthPreservesLastSuccessAfterFailure(t *testing.T) {
	store := openTestStore(t)
	successAt := time.Unix(100, 0).UTC()
	health := usage.SourceHealth{ID: "codex", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, LastAttemptAt: successAt, LastSuccessAt: successAt}
	report := usage.CollectReport{ID: "success", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, StartedAt: successAt, FinishedAt: successAt}
	if err := store.RecordCollectorOutcome(context.Background(), report, health, nil); err != nil {
		t.Fatal(err)
	}
	health.Status = usage.CollectStatusFailed
	health.LastAttemptAt = successAt.Add(time.Minute)
	health.LastSuccessAt = time.Time{}
	report.ID = "failed"
	report.Status = usage.CollectStatusFailed
	if err := store.RecordCollectorOutcome(context.Background(), report, health, nil); err != nil {
		t.Fatal(err)
	}
	var stored int64
	if err := store.db.QueryRow("SELECT last_success_at FROM collector_health WHERE source_tool=?", usage.SourceCodex).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != timestamp(successAt) {
		t.Fatalf("last success = %d, want %d", stored, timestamp(successAt))
	}
}

func TestRecordCollectorOutcomeRollsBackTogether(t *testing.T) {
	store := openTestStore(t)
	at := time.Unix(100, 0).UTC()
	seedReport := usage.CollectReport{ID: "seed", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, StartedAt: at, FinishedAt: at}
	seedHealth := usage.SourceHealth{ID: "shared-health-id", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, LastAttemptAt: at, LastSuccessAt: at}
	if err := store.RecordCollectorOutcome(context.Background(), seedReport, seedHealth, nil); err != nil {
		t.Fatal(err)
	}
	failingReport := seedReport
	failingReport.ID = "rolled-back-scan"
	failingHealth := seedHealth
	failingHealth.SourceID = usage.SourceClaude
	gap := usage.DataGap{ID: "rolled-back-gap", SourceID: usage.SourceClaude,
		From: at, To: at, Reason: "test", RecordedAt: at}
	if err := store.RecordCollectorOutcome(context.Background(), failingReport, failingHealth, []usage.DataGap{gap}); err == nil {
		t.Fatal("conflicting outcome succeeded")
	}
	for table, id := range map[string]string{"scan_runs": failingReport.ID, "data_gaps": gap.ID} {
		var count int
		if err := store.db.QueryRow("SELECT count(*) FROM "+table+" WHERE id=?", id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s partial row was committed", table)
		}
	}
	if got := rowCount(t, store, "usage_event_journal"); got != 1 {
		t.Fatalf("journal count after rollback = %d, want 1", got)
	}
}

func TestRecordCollectorOutcomeRollsBackWhenJournalFails(t *testing.T) {
	store := openTestStore(t)
	if _, err := store.db.Exec("DROP TABLE usage_event_journal"); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0).UTC()
	report := usage.CollectReport{ID: "scan", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, StartedAt: at, FinishedAt: at}
	health := usage.SourceHealth{ID: "codex", SourceID: usage.SourceCodex,
		Status: usage.CollectStatusComplete, LastAttemptAt: at, LastSuccessAt: at}
	if err := store.RecordCollectorOutcome(context.Background(), report, health, nil); err == nil {
		t.Fatal("collector outcome succeeded without event journal")
	}
	for _, table := range []string{"scan_runs", "collector_health"} {
		if got := rowCount(t, store, table); got != 0 {
			t.Fatalf("%s partial count = %d", table, got)
		}
	}
}
