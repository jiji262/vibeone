package collector

import (
	"context"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

type progressRecordingStore struct {
	*recordingStore
	mu       sync.Mutex
	progress []usage.CollectReport
}

func (store *progressRecordingStore) RecordScanProgress(_ context.Context, report usage.CollectReport) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.progress = append(store.progress, report)
	return nil
}

func progressCandidates(count int) []Candidate {
	candidates := make([]Candidate, 0, count)
	for index := 0; index < count; index++ {
		name := string(rune('a' + index))
		candidates = append(candidates, Candidate{Path: "/" + name, Scope: name, FileID: name,
			Identity: testIdentity(name), ParserVersion: "v1", Size: 1, ModifiedAt: time.Unix(1, 0).UTC()})
	}
	return candidates
}

func progressScan(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	return usage.IngestBatch{Status: usage.CollectStatusComplete},
		usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1}, nil
}

// The scan used to publish a single terminal usage:scan-progress event after
// the whole source finished, so the dashboard progress strip sat at 0 for the
// entire multi-hour first scan. The coordinator must publish throttled
// intermediate progress while candidates complete.
func TestCoordinatorPublishesThrottledIntermediateProgress(t *testing.T) {
	store := &progressRecordingStore{recordingStore: newRecordingStore()}
	source := &fakeCollector{id: "test", candidates: progressCandidates(3), scan: progressScan}
	coordinator := NewCoordinator(store, source)
	clock := time.Unix(1000, 0).UTC()
	coordinator.now = func() time.Time { clock = clock.Add(2 * time.Second); return clock }

	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) < 3 {
		t.Fatalf("intermediate progress events = %d, want one per candidate", len(store.progress))
	}
	previous := -1
	for _, report := range store.progress {
		if report.SourceID != "test" || report.Discovered != 3 {
			t.Fatalf("progress report = %+v, want sourceID/test discovered/3", report)
		}
		completed := report.Imported + report.Deduplicated + report.Skipped
		if completed <= previous {
			t.Fatalf("progress completed regressed: %d after %d", completed, previous)
		}
		previous = completed
	}
}

func TestCoordinatorThrottlesProgressToOnePerInterval(t *testing.T) {
	store := &progressRecordingStore{recordingStore: newRecordingStore()}
	source := &fakeCollector{id: "test", candidates: progressCandidates(3), scan: progressScan}
	coordinator := NewCoordinator(store, source)
	frozen := time.Unix(1000, 0).UTC()
	coordinator.now = func() time.Time { return frozen }

	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) != 1 {
		t.Fatalf("frozen clock progress events = %d, want exactly 1", len(store.progress))
	}
}

func TestCoordinatorRunsWithoutAProgressSink(t *testing.T) {
	store := newRecordingStore()
	source := &fakeCollector{id: "test", candidates: progressCandidates(2), scan: progressScan}
	if _, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.outcomes) == 0 {
		t.Fatal("terminal outcome missing without a progress sink")
	}
}

// Discovered counts candidate files, but Imported/Deduplicated/Skipped count
// facts (Claude reports len(requests) per flushed page, Codex reports 1 per
// file). Deriving progress from those mixed units made the strip read
// "16610/7110". CompletedCandidates must stay in candidate units.
func TestScanProgressCompletedStaysInCandidateUnits(t *testing.T) {
	store := &progressRecordingStore{recordingStore: newRecordingStore()}
	source := &fakeCollector{id: "test", candidates: progressCandidates(3),
		scan: func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
			// One file yielding many facts, exactly like a dense Claude session.
			return usage.IngestBatch{Status: usage.CollectStatusComplete},
				usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 5000}, nil
		}}
	coordinator := NewCoordinator(store, source)
	clock := time.Unix(1000, 0).UTC()
	coordinator.now = func() time.Time { clock = clock.Add(2 * time.Second); return clock }

	reports, err := coordinator.Run(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || reports[0].CompletedCandidates != 3 {
		t.Fatalf("terminal CompletedCandidates = %d, want 3", reports[0].CompletedCandidates)
	}
	for _, report := range store.progress {
		if report.CompletedCandidates > report.Discovered {
			t.Fatalf("progress %d/%d exceeds discovered", report.CompletedCandidates, report.Discovered)
		}
		if report.Imported < 5000 {
			t.Fatalf("Imported lost its fact-count meaning: %d", report.Imported)
		}
	}
	last := store.progress[len(store.progress)-1]
	if last.CompletedCandidates == 0 {
		t.Fatal("progress never reported completed candidates")
	}
}
