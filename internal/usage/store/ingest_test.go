package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

const testArtifactID = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestIngestIsIdempotentAndPreservesDimensions(t *testing.T) {
	store := openTestStore(t)
	batch := completeFactBatch()
	for range 2 {
		if err := store.Ingest(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
	wantCounts := map[string]int{
		"sessions": 1, "logical_requests": 1, "network_attempts": 1,
		"events": 1, "artifacts": 1, "observations": 1,
		"legacy_usage_daily": 1, "artifact_refs": 3, "collector_cursors": 1,
		"usage_event_journal": 2,
	}
	for table, want := range wantCounts {
		if got := rowCount(t, store, table); got != want {
			t.Errorf("%s count = %d, want %d", table, got, want)
		}
	}
	var device, terminal, capture string
	err := store.db.QueryRow(`SELECT device_id, terminal_id, capture_level
		FROM logical_requests WHERE id = 'request-1'`).Scan(&device, &terminal, &capture)
	if err != nil {
		t.Fatal(err)
	}
	if device != "device-1" || terminal != "terminal-1" || capture != "request_inferred" {
		t.Fatalf("stored dimensions = %q/%q/%q", device, terminal, capture)
	}
	assertLegacyDaily(t, store)
	var rollupExcluded int
	if err := store.db.QueryRow("SELECT rollup_excluded FROM observations WHERE id='observation-1'").Scan(&rollupExcluded); err != nil {
		t.Fatal(err)
	}
	if rollupExcluded != 1 {
		t.Fatalf("rollup_excluded = %d, want 1", rollupExcluded)
	}
	assertJournal(t, store, []string{"usage:updated", "usage:updated"})
}

func TestIngestPreservesAttemptToolCalls(t *testing.T) {
	store := openTestStore(t)
	batch := completeFactBatch()
	batch.Attempts[0].ToolCalls = 3
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	var calls int64
	if err := store.db.QueryRow("SELECT tool_calls FROM network_attempts WHERE id='attempt-1'").Scan(&calls); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("tool_calls = %d, want 3", calls)
	}
}

func TestIngestRollsBackFactsAndCheckpointTogether(t *testing.T) {
	store := openTestStore(t)
	seed := usage.IngestBatch{
		Status: usage.CollectStatusComplete,
		Checkpoint: &usage.CollectorCheckpoint{
			CollectorID: usage.SourceCodex, Scope: "default", Cursor: "old", UpdatedAt: time.Unix(10, 0),
		},
	}
	if err := store.Ingest(context.Background(), seed); err != nil {
		t.Fatal(err)
	}
	failing := completeFactBatch()
	failing.Sessions = nil
	failing.Requests[0].SessionID = "missing-session"
	failing.Checkpoint.Cursor = "new"
	failing.Checkpoint.UpdatedAt = time.Unix(20, 0)
	if err := store.Ingest(context.Background(), failing); err == nil {
		t.Fatal("invalid batch succeeded")
	}
	if got := rowCount(t, store, "logical_requests"); got != 0 {
		t.Fatalf("rolled-back request count = %d", got)
	}
	if got := rowCount(t, store, "legacy_usage_daily"); got != 0 {
		t.Fatalf("rolled-back legacy daily count = %d", got)
	}
	if got := cursorValue(t, store, usage.SourceCodex, "default"); got != "old" {
		t.Fatalf("cursor = %q, want old", got)
	}
	if got := rowCount(t, store, "usage_event_journal"); got != 1 {
		t.Fatalf("journal count after rollback = %d, want 1", got)
	}
}

func TestIngestRollsBackCheckpointWhenEventJournalFails(t *testing.T) {
	store := openTestStore(t)
	seed := usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &usage.CollectorCheckpoint{
		CollectorID: usage.SourceCodex, Scope: "default", Cursor: "old", Offset: 10,
		UpdatedAt: time.Unix(10, 0).UTC(),
	}}
	if err := store.Ingest(context.Background(), seed); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("DROP TABLE usage_event_journal"); err != nil {
		t.Fatal(err)
	}
	batch := completeFactBatch()
	batch.Checkpoint.Cursor = "new"
	batch.Checkpoint.Offset = 20
	if err := store.Ingest(context.Background(), batch); err == nil {
		t.Fatal("ingest succeeded without event journal")
	}
	for _, table := range []string{"sessions", "legacy_usage_daily"} {
		if got := rowCount(t, store, table); got != 0 {
			t.Fatalf("%s partial count = %d", table, got)
		}
	}
	if got := cursorValue(t, store, usage.SourceCodex, "default"); got != "old" {
		t.Fatalf("checkpoint = %q, want old", got)
	}
}

func TestIngestClearsPendingArtifactAtTerminalOutcome(t *testing.T) {
	store := openTestStore(t)
	batch := completeFactBatch()
	markPendingArtifact(testArtifactID)
	failing := batch
	failing.Sessions = nil
	failing.Requests = append([]usage.LogicalRequest(nil), batch.Requests...)
	failing.Requests[0].SessionID = "missing-session"
	if err := store.Ingest(context.Background(), failing); err == nil {
		t.Fatal("invalid batch succeeded")
	}
	if isPendingArtifact(testArtifactID) {
		t.Fatal("failed ingest left artifact pending")
	}
	markPendingArtifact(testArtifactID)
	if err := store.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if isPendingArtifact(testArtifactID) {
		t.Fatal("committed ingest left artifact pending")
	}
}

func TestIngestOnlyAdvancesCheckpointForCompleteBatch(t *testing.T) {
	store := openTestStore(t)
	batch := usage.IngestBatch{
		Status: usage.CollectStatusPartial,
		Checkpoint: &usage.CollectorCheckpoint{
			CollectorID: usage.SourceClaude, Cursor: "partial", UpdatedAt: time.Now(),
		},
	}
	if err := store.Ingest(context.Background(), batch); err == nil {
		t.Fatal("partial checkpoint succeeded")
	}
	if got := rowCount(t, store, "collector_cursors"); got != 0 {
		t.Fatalf("collector cursor count = %d", got)
	}
}

func TestIngestCheckpointOnlyDoesNotPublishUsageUpdated(t *testing.T) {
	store := openTestStore(t)
	checkpoint := usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: "checkpoint-only", Cursor: "42", UpdatedAt: time.Now()}
	if err := store.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, store, "usage_event_journal"); got != 0 {
		t.Fatalf("checkpoint-only journal rows = %d, want 0", got)
	}
	if got := cursorValue(t, store, checkpoint.CollectorID, checkpoint.Scope); got != checkpoint.Cursor {
		t.Fatalf("checkpoint = %q, want %q", got, checkpoint.Cursor)
	}
}

func TestIngestUpsertsLegacyDailyByNaturalIdentity(t *testing.T) {
	store := openTestStore(t)
	at := time.Unix(100, 0).UTC()
	artifact := usage.Artifact{ID: testArtifactID, SourceID: usage.SourceClaude,
		CapturedAt: at, CaptureLevel: usage.CaptureLevelSessionOnly}
	daily := usage.LegacyDailyUsage{ID: "old-id", SourceID: usage.SourceClaude,
		Date: "2026-08-09", Timezone: "UTC", ProviderCalls: 1,
		TotalTokens: usage.Int64(0), ArtifactID: artifact.ID, ImportedAt: at}
	if err := store.Ingest(context.Background(), usage.IngestBatch{
		Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{artifact}, LegacyDaily: []usage.LegacyDailyUsage{daily},
	}); err != nil {
		t.Fatal(err)
	}
	daily.ID = "stable-natural-id"
	daily.ProviderCalls = 7
	if err := store.Ingest(context.Background(), usage.IngestBatch{
		Status: usage.CollectStatusComplete, LegacyDaily: []usage.LegacyDailyUsage{daily},
	}); err != nil {
		t.Fatal(err)
	}
	var id string
	var calls int64
	if err := store.db.QueryRow("SELECT id, provider_calls FROM legacy_usage_daily").Scan(&id, &calls); err != nil {
		t.Fatal(err)
	}
	if id != daily.ID || calls != 7 || rowCount(t, store, "legacy_usage_daily") != 1 {
		t.Fatalf("legacy daily update = %q/%d", id, calls)
	}
	var refID string
	if err := store.db.QueryRow("SELECT entity_id FROM artifact_refs WHERE entity_type='legacy_daily'").Scan(&refID); err != nil {
		t.Fatal(err)
	}
	if refID != daily.ID {
		t.Fatalf("legacy artifact ref points to %q", refID)
	}
}

func completeFactBatch() usage.IngestBatch {
	at := time.Date(2026, 8, 9, 8, 30, 0, 0, time.FixedZone("local", 8*60*60))
	device := usage.DeviceIdentity{ID: "device-1", Name: "Laptop", OS: "darwin"}
	terminal := usage.TerminalIdentity{ID: "terminal-1", DeviceID: device.ID, Name: "zsh", Kind: "shell"}
	tokens := usage.TokenUsage{InputNonCached: usage.Int64(10), OutputReasoning: usage.Int64(2)}
	return usage.IngestBatch{
		Status:       usage.CollectStatusComplete,
		Sessions:     []usage.Session{{ID: "session-1", SourceID: usage.SourceCodex, NativeID: "native-1", Project: "cursorhub", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at.Add(time.Minute), TokenUsage: tokens}},
		Requests:     []usage.LogicalRequest{{ID: "request-1", SessionID: "session-1", SourceID: usage.SourceCodex, NativeID: "request-native-1", Model: "gpt", Device: device, Terminal: terminal, CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: at, EndedAt: at.Add(time.Second), TokenUsage: tokens}},
		Attempts:     []usage.NetworkAttempt{{ID: "attempt-1", RequestID: "request-1", SourceID: usage.SourceCodex, Model: "gpt", Device: device, Terminal: terminal, AttemptNumber: 1, CaptureLevel: usage.CaptureLevelRequestReported, StartedAt: at, EndedAt: at.Add(time.Second), TokenUsage: tokens}},
		Events:       []usage.Event{{ID: "event-1", SessionID: "session-1", RequestID: "request-1", AttemptID: "attempt-1", Sequence: 1, Type: "complete", At: at, CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: testArtifactID}},
		Artifacts:    []usage.Artifact{{ID: testArtifactID, SourceID: usage.SourceCodex, SizeBytes: 10, CapturedAt: at, CaptureLevel: usage.CaptureLevelTransportFull}},
		Observations: []usage.Observation{{ID: "observation-1", SourceID: usage.SourceCodex, SubjectType: "request", SubjectID: "request-1", Kind: "transcript", ObservedAt: at, CaptureLevel: usage.CaptureLevelRequestReported, ArtifactID: testArtifactID, RollupExcluded: true}},
		LegacyDaily:  []usage.LegacyDailyUsage{{ID: "legacy-1", SourceID: usage.SourceCodex, Date: "2026-08-09", Timezone: "Asia/Shanghai", ProviderCalls: 3, TurnsTotal: 2, ValidTurnsTotal: 1, InvalidTurnsTotal: 1, TokenUsage: tokens, TotalTokens: usage.Int64(12), ArtifactID: testArtifactID, ImportedAt: at}},
		Checkpoint:   &usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: "default", Cursor: "cursor-1", UpdatedAt: at},
	}
}

func assertLegacyDaily(t *testing.T, store *Store) {
	t.Helper()
	const query = `SELECT source_tool, usage_date, timezone, provider_calls, turns_total,
		valid_turns_total, invalid_turns_total, input_non_cached, output_reasoning,
		total_tokens, artifact_id, imported_at FROM legacy_usage_daily WHERE id='legacy-1'`
	var source, date, timezone, artifact string
	var calls, turns, valid, invalid, input, output, total, imported int64
	err := store.db.QueryRow(query).Scan(&source, &date, &timezone, &calls, &turns,
		&valid, &invalid, &input, &output, &total, &artifact, &imported)
	if err != nil {
		t.Fatal(err)
	}
	if source != usage.SourceCodex || date != "2026-08-09" || timezone != "Asia/Shanghai" ||
		calls != 3 || turns != 2 || valid != 1 || invalid != 1 || input != 10 || output != 2 ||
		total != 12 || artifact != testArtifactID || imported != timestamp(time.Date(2026, 8, 9, 0, 30, 0, 0, time.UTC)) {
		t.Fatal("legacy daily fields were not preserved")
	}
}

func rowCount(t *testing.T, store *Store, table string) int {
	t.Helper()
	var count int
	if err := store.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func cursorValue(t *testing.T, store *Store, collector, scope string) string {
	t.Helper()
	var cursor string
	err := store.db.QueryRow(`SELECT cursor FROM collector_cursors
		WHERE collector_id = ? AND scope = ?`, collector, scope).Scan(&cursor)
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}

func assertJournal(t *testing.T, store *Store, want []string) {
	t.Helper()
	rows, err := store.db.Query("SELECT cursor, name FROM usage_event_journal ORDER BY cursor")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var cursor int64
		var name string
		if err := rows.Scan(&cursor, &name); err != nil {
			t.Fatal(err)
		}
		if cursor != int64(len(names)+1) {
			t.Fatalf("journal cursor = %d, want %d", cursor, len(names)+1)
		}
		names = append(names, name)
	}
	if len(names) != len(want) {
		t.Fatalf("journal names = %v, want %v", names, want)
	}
	for index := range want {
		if names[index] != want[index] {
			t.Fatalf("journal names = %v, want %v", names, want)
		}
	}
}
