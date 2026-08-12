package collector

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestCoordinatorPausesBackfillForLowSpaceAndResumes(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{
		{Path: "recent", Scope: "recent", Identity: testIdentity("recent"), Size: 100, ModifiedAt: now.AddDate(0, 0, -1)},
		{Path: "private/backfill", Scope: "old", Identity: testIdentity("old"), Size: 100, ModifiedAt: now.AddDate(0, 0, -100)},
	}}
	scans := map[string]int{}
	source.scan = func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans[candidate.Scope]++
		checkpoint := usage.CollectorCheckpoint{Offset: candidate.Size}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint},
			usage.CollectReport{Imported: 1}, nil
	}
	free := uint64(124)
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	err := coordinator.ConfigureBackfillSpaceGuard(BackfillSpaceGuard{
		UsageDataRoot: "/usage-data",
		DiskStat:      func(context.Context, string) (uint64, error) { return free, nil },
		Estimator:     func(context.Context, Candidate) (uint64, error) { return 100, nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	reports, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if scans["recent"] != 1 || scans["old"] != 0 {
		t.Fatalf("scan counts = %#v, want recent continue and backfill zero reads", scans)
	}
	if strings.Contains(strings.Join(store.loads, ","), "old") {
		t.Fatalf("backfill checkpoint loaded before preflight: %#v", store.loads)
	}
	assertLowSpaceOutcome(t, reports[0], store.allGaps())

	free = 125
	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if scans["old"] != 1 {
		t.Fatalf("backfill did not resume after space recovery: %#v", scans)
	}
}

func assertLowSpaceOutcome(t *testing.T, report usage.CollectReport, gaps []usage.DataGap) {
	t.Helper()
	if report.Status != usage.CollectStatusPartial || report.Imported != 1 || report.Skipped != 1 {
		t.Fatalf("low-space report = %#v", report)
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, "free_bytes=124 required_bytes=125") {
		t.Fatalf("low-space gaps = %#v", gaps)
	}
	if strings.Contains(gaps[0].Reason, "private/backfill") || gaps[0].Action == "" || !gaps[0].Recoverable {
		t.Fatalf("unsafe low-space gap = %#v", gaps[0])
	}
}

func TestRequiredBackfillBytesRoundsAndChecksOverflow(t *testing.T) {
	tests := map[uint64]uint64{0: 0, 1: 2, 4: 5, 100: 125}
	for estimated, want := range tests {
		got, err := requiredBackfillBytes(estimated)
		if err != nil || got != want {
			t.Fatalf("requiredBackfillBytes(%d) = %d, %v; want %d", estimated, got, err, want)
		}
	}
	if _, err := requiredBackfillBytes(math.MaxUint64); err == nil {
		t.Fatal("overflow must be rejected")
	}
}

type frozenPhaseCollector struct {
	fakeCollector
	backfill map[string]bool
	calls    map[string]int
}

func (source *frozenPhaseCollector) IsBackfillCandidate(candidate Candidate) bool {
	source.calls[candidate.Path]++
	return source.backfill[candidate.Path]
}

func TestBackfillProviderPhaseIsFrozenAndControlsOrdering(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	source := &frozenPhaseCollector{fakeCollector: fakeCollector{id: "phase", candidates: []Candidate{
		{Path: "new-backfill", Identity: testIdentity("new"), ModifiedAt: now.Add(-time.Hour)},
		{Path: "old-recent", Identity: testIdentity("old"), ModifiedAt: now.AddDate(0, 0, -100)},
	}}, backfill: map[string]bool{"new-backfill": true}, calls: map[string]int{}}
	var order []string
	source.scan = func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		order = append(order, candidate.Path)
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
	}
	coordinator := NewCoordinator(newRecordingStore(), source)
	coordinator.now = func() time.Time { return now }
	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "old-recent,new-backfill" {
		t.Fatalf("provider phase order = %v", order)
	}
	if source.calls["new-backfill"] != 1 || source.calls["old-recent"] != 1 {
		t.Fatalf("provider phase was not frozen: %#v", source.calls)
	}
}

func TestCoordinatorPreflightsEntireBackfillBatchBeforeCursorRead(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	scans := map[string]int{}
	source := fakeCollector{id: usage.SourceCodex, candidates: backfillBatchCandidates(now)}
	source.scan = func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans[candidate.Scope]++
		checkpoint := usage.CollectorCheckpoint{Offset: candidate.Size}
		return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint}, usage.CollectReport{}, nil
	}
	free := uint64(125)
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	coordinator.batchSize = 2
	configureBatchGuard(t, coordinator, &free)

	reports, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	assertBatchPaused(t, reports[0], store, scans)

	free = 250
	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if scans["old-a"] != 1 || scans["old-b"] != 1 {
		t.Fatalf("backfill did not resume as a batch: %#v", scans)
	}
}

func backfillBatchCandidates(now time.Time) []Candidate {
	return []Candidate{
		{Path: "old-a", Scope: "old-a", Identity: testIdentity("old-a"), Size: 100, ModifiedAt: now.AddDate(0, 0, -100)},
		{Path: "old-b", Scope: "old-b", Identity: testIdentity("old-b"), Size: 100, ModifiedAt: now.AddDate(0, 0, -101)},
	}
}

func configureBatchGuard(t *testing.T, coordinator *Coordinator, free *uint64) {
	t.Helper()
	err := coordinator.ConfigureBackfillSpaceGuard(BackfillSpaceGuard{
		UsageDataRoot: "/usage-data",
		DiskStat:      func(context.Context, string) (uint64, error) { return *free, nil },
		Estimator:     func(context.Context, Candidate) (uint64, error) { return 100, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertBatchPaused(t *testing.T, report usage.CollectReport, store *recordingStore, scans map[string]int) {
	t.Helper()
	if scans["old-a"] != 0 || scans["old-b"] != 0 || len(store.loads) != 0 {
		t.Fatalf("backfill read before whole-batch preflight: scans=%#v loads=%#v", scans, store.loads)
	}
	if report.Status != usage.CollectStatusPartial || report.Skipped != 2 || !report.Recoverable {
		t.Fatalf("low-space batch report = %#v", report)
	}
	gaps := store.allGaps()
	if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, "free_bytes=125 required_bytes=250") {
		t.Fatalf("low-space batch gaps = %#v", gaps)
	}
}

func TestBackfillBatchEstimateRejectsOverflow(t *testing.T) {
	guard := BackfillSpaceGuard{Estimator: func(_ context.Context, candidate Candidate) (uint64, error) {
		if candidate.Scope == "max" {
			return math.MaxUint64, nil
		}
		return 1, nil
	}}
	targets := []scanTarget{
		{candidate: Candidate{Scope: "max"}, backfill: true},
		{candidate: Candidate{Scope: "one"}, backfill: true},
	}
	if _, err := guard.estimateBatch(context.Background(), targets); err == nil {
		t.Fatal("overflowing batch estimate must be rejected")
	}
}

func TestCoordinatorPersistsBatchLowSpaceGapWhenRecentScanCancels(t *testing.T) {
	now := time.Date(2026, 8, 9, 8, 0, 0, 0, time.UTC)
	store := newRecordingStore()
	oldScans := 0
	source := fakeCollector{id: usage.SourceCodex, candidates: []Candidate{
		{Path: "recent", Scope: "recent", Identity: testIdentity("recent-cancel"), Size: 100, ModifiedAt: now.Add(-time.Hour)},
		{Path: "old", Scope: "old", Identity: testIdentity("old-cancel"), Size: 100, ModifiedAt: now.AddDate(0, 0, -100)},
	}}
	source.scan = func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		if candidate.Scope == "recent" {
			return usage.IngestBatch{}, usage.CollectReport{}, context.Canceled
		}
		oldScans++
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	free := uint64(124)
	coordinator := NewCoordinator(store, source)
	coordinator.now = func() time.Time { return now }
	coordinator.batchSize = 2
	configureBatchGuard(t, coordinator, &free)

	_, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want cancellation", err)
	}
	if oldScans != 0 || strings.Contains(strings.Join(store.loads, ","), "old") {
		t.Fatalf("canceled batch read old backfill: scans=%d loads=%#v", oldScans, store.loads)
	}
	gaps := store.allGaps()
	if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, "free_bytes=124 required_bytes=125") {
		t.Fatalf("canceled batch lost low-space gap: %#v", gaps)
	}
}
