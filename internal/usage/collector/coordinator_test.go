package collector

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestCoordinatorScansRecentBeforeBackfillAndPersistsReports(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.FixedZone("test", 8*60*60))
	candidates := []Candidate{
		{Path: "old", Scope: "old", Identity: testIdentity("old"), Size: 100, ModifiedAt: now.AddDate(0, 0, -100)},
		{Path: "recent", Scope: "recent", Identity: testIdentity("recent"), Size: 100, ModifiedAt: now.AddDate(0, 0, -10)},
		{Path: "newest", Scope: "newest", Identity: testIdentity("newest"), Size: 100, ModifiedAt: now.AddDate(0, 0, -1)},
	}
	store := newRecordingStore()
	store.checkpoints["recent"] = usage.CollectorCheckpoint{Offset: 7}
	sequences := map[string][2]int64{"newest": {10, 11}, "recent": {12, 13}, "old": {14, 15}}
	var order []string
	var offsets []int64
	source := fakeCollector{id: usage.SourceCodex, candidates: candidates}
	source.scan = func(_ context.Context, candidate Candidate, cursor Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		order = append(order, candidate.Path)
		offsets = append(offsets, cursor.Offset)
		checkpoint := usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: candidate.Scope, Offset: cursor.Offset + 1}
		sequence := sequences[candidate.Path]
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint},
			usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1, SequenceStart: sequence[0], SequenceEnd: sequence[1]}, nil
	}
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	coordinator.producerID = "test-producer"

	settings := usage.DefaultSettings()
	reports, err := coordinator.Run(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "newest,recent,old" {
		t.Fatalf("scan order = %v, want recent newest-first before backfill", order)
	}
	if len(offsets) != 3 || offsets[1] != 7 {
		t.Fatalf("loaded cursor offsets = %v, want recent offset 7", offsets)
	}
	assertScanSummary(t, reports, store, now)
}

func TestCoordinatorCoalescesUnchangedScanProgressPerSource(t *testing.T) {
	const candidatesPerSource = 8500
	store := newRecordingStore()
	candidates := make([]Candidate, candidatesPerSource)
	for index := range candidates {
		name := strconv.Itoa(index)
		candidates[index] = Candidate{Path: "unchanged-" + name, Scope: name, Identity: testIdentity(name)}
	}
	source := fakeCollector{id: usage.SourceCodex, candidates: candidates}
	source.scan = func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		checkpoint := usage.CollectorCheckpoint{Offset: candidate.Size}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}, usage.CollectReport{Status: usage.CollectStatusComplete}, nil
	}
	if _, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.outcomes) != 1 {
		t.Fatalf("unchanged scan outcomes = %d, want 1 per source", len(store.outcomes))
	}
}

func assertScanSummary(t *testing.T, reports []usage.CollectReport, store *recordingStore, now time.Time) {
	t.Helper()
	if len(reports) != 1 || reports[0].Discovered != 3 || reports[0].Imported != 3 {
		t.Fatalf("reports = %#v", reports)
	}
	if reports[0].Status != usage.CollectStatusComplete || reports[0].ProducerID != "test-producer" {
		t.Fatalf("report status/producer = %q/%q", reports[0].Status, reports[0].ProducerID)
	}
	if reports[0].SequenceStart != 10 || reports[0].SequenceEnd != 15 {
		t.Fatalf("report sequence = %d..%d, want 10..15", reports[0].SequenceStart, reports[0].SequenceEnd)
	}
	if len(store.ingested) != 3 || len(store.outcomes) != 1 {
		t.Fatalf("ingest/outcome counts = %d/%d", len(store.ingested), len(store.outcomes))
	}
	health := store.outcomes[0].health
	if health.Imported != 3 || !health.LastSuccessAt.Equal(now.UTC()) {
		t.Fatalf("health = %#v", health)
	}
	if health.SequenceStart != 10 || health.SequenceEnd != 15 {
		t.Fatalf("health sequence = %d..%d, want 10..15", health.SequenceStart, health.SequenceEnd)
	}
}

func TestCoordinatorNeverAdvancesNonCompleteBatchCheckpoint(t *testing.T) {
	statuses := []usage.CollectStatus{
		usage.CollectStatusPartial,
		usage.CollectStatusSkipped,
		usage.CollectStatusFailed,
	}
	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			store := newRecordingStore()
			source := fakeCollector{id: usage.SourceClaude, candidates: []Candidate{{Path: "session", Scope: "session", Identity: testIdentity("session"), Size: 100}}}
			source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
				checkpoint := usage.CollectorCheckpoint{CollectorID: usage.SourceClaude, Scope: "session", Offset: 99}
				return usage.IngestBatch{Status: status, Checkpoint: &checkpoint}, usage.CollectReport{Status: status}, nil
			}
			_, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
			if err != nil {
				t.Fatal(err)
			}
			// checkpoint 被剥除后批次已空,连 Ingest 都不该发生(零写入)。
			if len(store.ingested) != 0 {
				t.Fatalf("ingested batch = %#v, stripped-empty batch must not be ingested", store.ingested)
			}
		})
	}
}

func TestCoordinatorChecksTombstoneBeforeScanning(t *testing.T) {
	store := newRecordingStore()
	deleted := testIdentity("deleted")
	store.tombstones[string(deleted)] = true
	scans := 0
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{
		Path: "deleted", Scope: "deleted", Identity: deleted,
	}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	reports, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if scans != 0 || len(store.ingested) != 0 {
		t.Fatalf("scans/ingests = %d/%d, want tombstone preflight skip", scans, len(store.ingested))
	}
	if len(reports) != 1 || reports[0].Skipped != 1 || reports[0].Status != usage.CollectStatusSkipped {
		t.Fatalf("report = %#v", reports)
	}
}

func TestCoordinatorRecordsStructuredGapAndFailedHealth(t *testing.T) {
	now := time.Date(2026, 8, 9, 1, 2, 3, 0, time.UTC)
	from := now.Add(-time.Hour)
	store := newRecordingStore()
	source := fakeCollector{id: usage.SourceClaude, candidates: []Candidate{{Path: "broken", Scope: "broken", Identity: testIdentity("broken")}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		return usage.IngestBatch{Status: usage.CollectStatusFailed}, usage.CollectReport{Status: usage.CollectStatusFailed}, &GapError{
			Reason: GapReasonParse, From: from, To: now, SequenceStart: 8, SequenceEnd: 10, Recoverable: true,
			Action: "repair source line", Err: errors.New("malformed JSON"),
		}
	}
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	_, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err == nil || !strings.Contains(err.Error(), "malformed JSON") {
		t.Fatalf("run error = %v", err)
	}
	gaps := store.allGaps()
	if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, GapReasonParse) {
		t.Fatalf("gaps = %#v", gaps)
	}
	if gaps[0].Action != "repair source line" || !gaps[0].Recoverable {
		t.Fatalf("gap recovery = %#v", gaps[0])
	}
	if gaps[0].SequenceStart != 8 || gaps[0].SequenceEnd != 10 {
		t.Fatalf("gap sequence = %d..%d", gaps[0].SequenceStart, gaps[0].SequenceEnd)
	}
	if len(store.outcomes) != 1 || store.outcomes[0].report.Status != usage.CollectStatusFailed {
		t.Fatalf("scan outcomes = %#v", store.outcomes)
	}
	health := store.outcomes[0].health
	if health.Status != usage.CollectStatusFailed || health.LastError == "" {
		t.Fatalf("health = %#v", health)
	}
	if !health.Recoverable || health.Action != "repair source line" {
		t.Fatalf("health recovery = %#v", health)
	}
}

func TestCoordinatorClassifiesPermissionSpaceAndRealtimeGaps(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantReason string
		wantAction string
	}{
		{name: "permission", err: os.ErrPermission, wantReason: GapReasonPermission, wantAction: "read access"},
		{name: "space", err: syscall.ENOSPC, wantReason: GapReasonStorage, wantAction: "free local storage"},
		{name: "realtime", err: &GapError{Reason: GapReasonRealtime, Action: "restart capture", Err: errors.New("sequence 8..10")}, wantReason: GapReasonRealtime, wantAction: "restart capture"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := newRecordingStore()
			source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{Path: test.name, Scope: test.name, Identity: testIdentity(test.name)}}}
			source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
				return usage.IngestBatch{Status: usage.CollectStatusFailed}, usage.CollectReport{}, test.err
			}
			_, _ = NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings())
			gaps := store.allGaps()
			if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, test.wantReason) {
				t.Fatalf("gaps = %#v, want reason %q", gaps, test.wantReason)
			}
			if !strings.Contains(gaps[0].Action, test.wantAction) {
				t.Fatalf("action = %q, want %q", gaps[0].Action, test.wantAction)
			}
		})
	}
}

func TestMergeReportPreservesZeroSequenceStart(t *testing.T) {
	total := usage.CollectReport{Status: usage.CollectStatusSkipped}
	mergeReport(&total, usage.CollectReport{Status: usage.CollectStatusComplete, SequenceStart: 0, SequenceEnd: 5})
	mergeReport(&total, usage.CollectReport{Status: usage.CollectStatusComplete, SequenceStart: 10, SequenceEnd: 15})
	if total.SequenceStart != 0 || total.SequenceEnd != 15 {
		t.Fatalf("merged sequence = %d..%d, want 0..15", total.SequenceStart, total.SequenceEnd)
	}
}

func TestCoordinatorSkipsDisabledToolSource(t *testing.T) {
	store := newRecordingStore()
	scans := 0
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{{Path: "disabled", Identity: testIdentity("disabled")}}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
	}
	settings := usage.DefaultSettings()
	settings.Sources.Codex.Enabled = false
	reports, err := NewCoordinator(store, source).Run(context.Background(), settings)
	if err != nil || scans != 0 || len(reports) != 0 {
		t.Fatalf("disabled run = reports %#v, scans %d, error %v", reports, scans, err)
	}
}

func TestCandidateBatchesPreserveOrderAndLimitSize(t *testing.T) {
	candidates := []Candidate{{Path: "a"}, {Path: "b"}, {Path: "c"}, {Path: "d"}, {Path: "e"}}
	batches := candidateBatches(candidates, 2)
	if len(batches) != 3 || len(batches[0]) != 2 || len(batches[1]) != 2 || len(batches[2]) != 1 {
		t.Fatalf("batch sizes = %#v", batches)
	}
	if batches[0][0].Path != "a" || batches[2][0].Path != "e" {
		t.Fatalf("batch order = %#v", batches)
	}
}
