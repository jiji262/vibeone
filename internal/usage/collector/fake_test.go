package collector

import (
	"context"
	"sync"

	"cursor/internal/usage"
)

type fakeCollector struct {
	id          string
	candidates  []Candidate
	discover    error
	discoverFn  func(context.Context) error
	diagnostics []DiscoveryDiagnostic
	scan        func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error)
}

func (collector fakeCollector) ID() string { return collector.id }

func (collector fakeCollector) Discover(ctx context.Context, _ usage.Settings) ([]Candidate, error) {
	if collector.discoverFn != nil {
		return append([]Candidate(nil), collector.candidates...), collector.discoverFn(ctx)
	}
	return append([]Candidate(nil), collector.candidates...), collector.discover
}

func (collector fakeCollector) Scan(ctx context.Context, candidate Candidate, cursor Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	return collector.scan(ctx, candidate, cursor)
}

func (collector *fakeCollector) TakeDiscoveryDiagnostics() []DiscoveryDiagnostic {
	diagnostics := collector.diagnostics
	collector.diagnostics = nil
	return diagnostics
}

type recordingStore struct {
	mu          sync.Mutex
	checkpoints map[string]usage.CollectorCheckpoint
	tombstones  map[string]bool
	ingested    []usage.IngestBatch
	outcomes    []recordedOutcome
	loads       []string
}

type recordedOutcome struct {
	report usage.CollectReport
	health usage.SourceHealth
	gaps   []usage.DataGap
}

func newRecordingStore() *recordingStore {
	return &recordingStore{checkpoints: map[string]usage.CollectorCheckpoint{}, tombstones: map[string]bool{}}
}

func testIdentity(nativeID string) CandidateIdentity {
	identity, err := NewCandidateIdentity("test", nativeID)
	if err != nil {
		panic(err)
	}
	return identity
}

func (store *recordingStore) Ingest(_ context.Context, batch usage.IngestBatch) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.ingested = append(store.ingested, batch)
	return nil
}

func (store *recordingStore) LoadCheckpoint(_ context.Context, _, scope string) (usage.CollectorCheckpoint, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.loads = append(store.loads, scope)
	checkpoint, ok := store.checkpoints[scope]
	return checkpoint, ok, nil
}

func (store *recordingStore) IsTombstoned(_ context.Context, identity string) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.tombstones[identity], nil
}

func (store *recordingStore) RecordCollectorOutcome(ctx context.Context, report usage.CollectReport, health usage.SourceHealth, gaps []usage.DataGap) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	store.outcomes = append(store.outcomes, recordedOutcome{report: report, health: health, gaps: append([]usage.DataGap(nil), gaps...)})
	return nil
}

func (store *recordingStore) allGaps() []usage.DataGap {
	store.mu.Lock()
	defer store.mu.Unlock()
	var gaps []usage.DataGap
	for _, outcome := range store.outcomes {
		gaps = append(gaps, outcome.gaps...)
	}
	return gaps
}

var _ IngestStore = (*recordingStore)(nil)
