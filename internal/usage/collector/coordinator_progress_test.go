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

// plannedProgressCollector 与生产的 Claude/Codex 采集器同形态:发现期候选没有 Scope,
// 会话 scope 到 PrepareScan 才知道。
type plannedProgressCollector struct {
	*fakeCollector
	prepare func(context.Context, []Candidate) error
}

func (source *plannedProgressCollector) PrepareScanRun(ctx context.Context, candidates []Candidate) error {
	return source.prepare(ctx, candidates)
}

func (source *plannedProgressCollector) PrepareScan(_ context.Context, candidate Candidate) (Candidate, error) {
	candidate.Scope = candidate.FileID
	candidate.Identity = testIdentity(candidate.FileID)
	return candidate, nil
}

func discoveredProgressCandidates(count int) []Candidate {
	candidates := progressCandidates(count)
	for index := range candidates {
		candidates[index].Scope, candidates[index].Identity = "", ""
	}
	return candidates
}

// scopedProgressStore 按会话 scope 整批返回 checkpoint,与生产 store 一致。
type scopedProgressStore struct {
	*progressRecordingStore
	scopes map[string]struct{}
}

func (store *scopedProgressStore) ListCheckpointScopes(context.Context, string) (map[string]struct{}, error) {
	return store.scopes, nil
}

func (store *scopedProgressStore) ListCheckpoints(context.Context, string) (map[string]usage.CollectorCheckpoint, error) {
	checkpoints := make(map[string]usage.CollectorCheckpoint, len(store.scopes))
	for scope := range store.scopes {
		checkpoints[scope] = usage.CollectorCheckpoint{CollectorID: "test", Scope: scope, Path: "/" + scope}
	}
	return checkpoints, nil
}

// 预检缓存全部命中,但有会话从没落过 checkpoint(上次在导入前被打断):预检期保持静默,
// 进入扫描循环时立刻上报待处理,不必等第一个文件扫完。
func TestCoordinatorReportsPendingWorkForPreparedButUnimportedCandidates(t *testing.T) {
	store := &scopedProgressStore{
		progressRecordingStore: &progressRecordingStore{recordingStore: newRecordingStore()},
		scopes:                 map[string]struct{}{"a": {}},
	}
	scanned := 0
	source := &plannedProgressCollector{
		fakeCollector: &fakeCollector{id: "test", candidates: discoveredProgressCandidates(2),
			scan: func(ctx context.Context, candidate Candidate, cursor Cursor) (usage.IngestBatch, usage.CollectReport, error) {
				if scanned == 0 && (len(store.progress) != 1 || !store.progress[0].PendingWork || store.progress[0].Phase != "") {
					t.Errorf("扫描第一个文件前的进度 = %+v,want 一条非预检的 pendingWork", store.progress)
				}
				scanned++
				return progressScan(ctx, candidate, cursor)
			}},
		prepare: func(ctx context.Context, candidates []Candidate) error {
			ReportPrepareProgress(ctx, PrepareProgress{Prepared: 2, Total: len(candidates), Staged: 0})
			return nil
		},
	}
	if _, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if scanned != 2 {
		t.Fatalf("scanned = %d, want 2", scanned)
	}
}

func TestCoordinatorReportsPreparingAndPendingWorkBeforeCandidateScan(t *testing.T) {
	store := &scopedProgressStore{
		progressRecordingStore: &progressRecordingStore{recordingStore: newRecordingStore()},
		scopes:                 map[string]struct{}{"a": {}}, // b 未 checkpoint → 有待处理工作量
	}
	source := &plannedProgressCollector{
		fakeCollector: &fakeCollector{
			id:         "test",
			candidates: discoveredProgressCandidates(2),
			scan: func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
				if candidate.Scope == "a" {
					return usage.IngestBatch{Status: usage.CollectStatusComplete},
						usage.CollectReport{Status: usage.CollectStatusComplete, Skipped: 1}, nil
				}
				return usage.IngestBatch{Status: usage.CollectStatusComplete},
					usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1}, nil
			},
		},
		prepare: func(ctx context.Context, candidates []Candidate) error {
			ReportPrepareProgress(ctx, PrepareProgress{Prepared: 1, Total: len(candidates), Staged: 1})
			ReportPrepareProgress(ctx, PrepareProgress{Prepared: 2, Total: len(candidates), Staged: 1})
			return nil
		},
	}
	coordinator := NewCoordinator(store, source)
	clock := time.Unix(1000, 0).UTC()
	coordinator.now = func() time.Time { clock = clock.Add(2 * time.Second); return clock }

	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) < 4 {
		t.Fatalf("expected preparing + transition + scan progress events, got %+v", store.progress)
	}
	if store.progress[0].Phase != "preparing" || !store.progress[0].PendingWork || store.progress[0].CompletedCandidates != 0 {
		t.Fatalf("first progress event = %+v, want initial preparing with pendingWork", store.progress[0])
	}
	sawPrepared := false
	sawScanPending := false
	for _, report := range store.progress {
		if report.Phase == "preparing" && report.PreparedCandidates > 0 && report.PendingWork {
			sawPrepared = true
		}
		if report.Phase == "" && report.PendingWork {
			sawScanPending = true
		}
	}
	if !sawPrepared || !sawScanPending {
		t.Fatalf("progress sequence missing preparing/scan pendingWork: %+v", store.progress)
	}
}

func TestCoordinatorKeepsPureSkipPlannedRunSilentDuringPrepare(t *testing.T) {
	store := &scopedProgressStore{
		progressRecordingStore: &progressRecordingStore{recordingStore: newRecordingStore()},
		scopes:                 map[string]struct{}{"a": {}, "b": {}},
	}
	source := &plannedProgressCollector{
		fakeCollector: &fakeCollector{
			id:         "test",
			candidates: discoveredProgressCandidates(2),
			scan: func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
				return usage.IngestBatch{Status: usage.CollectStatusComplete},
					usage.CollectReport{Status: usage.CollectStatusComplete, Skipped: 1}, nil
			},
		},
		prepare: func(ctx context.Context, candidates []Candidate) error {
			// Staged=0: 全部命中缓存,无变化文件。
			ReportPrepareProgress(ctx, PrepareProgress{Prepared: 2, Total: len(candidates), Staged: 0})
			return nil
		},
	}
	coordinator := NewCoordinator(store, source)
	clock := time.Unix(1000, 0).UTC()
	coordinator.now = func() time.Time { clock = clock.Add(2 * time.Second); return clock }

	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	for _, report := range store.progress {
		if report.Phase == "preparing" || report.PendingWork {
			t.Fatalf("pure-skip run should not emit preparing/pendingWork: %+v", report)
		}
	}
}
