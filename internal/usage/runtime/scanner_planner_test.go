package runtime

import (
	"context"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
)

type historyPlanningCollector struct {
	candidates []collector.Candidate
	prepared   []string
}

func (source *historyPlanningCollector) ID() string { return usage.SourceCodex }

func (source *historyPlanningCollector) Discover(context.Context, usage.Settings) ([]collector.Candidate, error) {
	return append([]collector.Candidate(nil), source.candidates...), nil
}

func (source *historyPlanningCollector) PrepareScan(ctx context.Context, candidate collector.Candidate) (collector.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return collector.Candidate{}, err
	}
	source.prepared = append(source.prepared, candidate.Path)
	return candidate, nil
}

func (source *historyPlanningCollector) Scan(context.Context, collector.Candidate, collector.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
}

func TestScannerFiltersHistoryBeforePreparingScan(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	free := uint64(1 << 20)
	source := &historyPlanningCollector{candidates: []collector.Candidate{
		plannerCandidate(t, "old", now.AddDate(0, 0, -100)),
		plannerCandidate(t, "recent", now.Add(-time.Hour)),
	}}
	scanner := mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: usage.DefaultSettings()},
		Coordinator: CollectorCoordinator{Store: &recordingIngestStore{},
			BackfillSpaceGuard: testSpaceGuard(&free)},
		Collectors: []collector.Collector{source}, IndexRebuilder: &recordingRebuilder{},
		Now: func() time.Time { return now },
	})
	_, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
			Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(source.prepared, []string{"recent"}) {
		t.Fatalf("prepared candidates = %v, want only recent candidate", source.prepared)
	}
}

type largeLegacyCollector struct{ candidate collector.Candidate }

func (source *largeLegacyCollector) ID() string { return usage.SourceCodex }
func (source *largeLegacyCollector) Discover(context.Context, usage.Settings) ([]collector.Candidate, error) {
	return []collector.Candidate{source.candidate}, nil
}
func (source *largeLegacyCollector) Scan(context.Context, collector.Candidate, collector.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	return usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: make([]usage.Session, collector.MaxScanPageFacts+1)}, usage.CollectReport{}, nil
}

func TestHistoryWrapperPreservesNonPagedCollectorBehavior(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	free := uint64(1 << 20)
	source := &largeLegacyCollector{candidate: plannerCandidate(t, "legacy-large", now.Add(-time.Hour))}
	store := &recordingIngestStore{}
	scanner := mustScanner(t, ScannerConfig{
		Settings:    &fixedSettings{settings: usage.DefaultSettings()},
		Coordinator: CollectorCoordinator{Store: store, BackfillSpaceGuard: testSpaceGuard(&free)},
		Collectors:  []collector.Collector{source}, IndexRebuilder: &recordingRebuilder{},
		Now: func() time.Time { return now },
	})
	_, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
			Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90,
		},
	})
	if err != nil || store.ingests != 1 {
		t.Fatalf("legacy filtered scan error/ingests = %v/%d", err, store.ingests)
	}
}

func plannerCandidate(t *testing.T, path string, modifiedAt time.Time) collector.Candidate {
	t.Helper()
	identity, err := collector.NewCandidateIdentity(usage.SourceCodex, path)
	if err != nil {
		t.Fatal(err)
	}
	return collector.Candidate{Path: path, Scope: path, Identity: identity, Size: 100, ModifiedAt: modifiedAt}
}
