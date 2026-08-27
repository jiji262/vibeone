package runtime

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
)

func TestScanControllerMapsSchedulerSubmission(t *testing.T) {
	scheduler := &recordingScheduler{submission: agent.ScanSubmission{
		State: agent.ScanStateCompleted, QueueToken: "queue-1", RunToken: "run-1", Failed: true,
		Job: agent.ScanJob{Request: usage.ScanRequest{Mode: usage.ScanModeScan, SourceIDs: []string{usage.SourceCodex}}},
	}}
	controller, err := NewScanController(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	request := usage.ScanRequest{Mode: usage.ScanModeScan, SourceIDs: []string{usage.SourceCodex}}
	result, err := controller.Submit(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != "completed" || result.QueueToken != "queue-1" || result.RunToken != "run-1" || !result.Failed || !reflect.DeepEqual(result.Request, request) {
		t.Fatalf("mapped submission = %#v", result)
	}
	result.Request.SourceIDs[0] = usage.SourceClaude
	if scheduler.submission.Job.Request.SourceIDs[0] != usage.SourceCodex {
		t.Fatal("result aliases scheduler-owned request")
	}
	status, err := controller.Status(context.Background(), "queue-1")
	if err != nil || status.State != "completed" || !status.Failed || status.Request.SourceIDs[0] != usage.SourceCodex {
		t.Fatalf("mapped status = %#v err=%v", status, err)
	}
}

func TestScanControllerHonorsCanceledContext(t *testing.T) {
	scheduler := &recordingScheduler{}
	controller, err := NewScanController(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = controller.Submit(ctx, usage.ScanRequest{Mode: usage.ScanModeScan})
	if !errors.Is(err, context.Canceled) || scheduler.calls != 0 {
		t.Fatalf("Submit() error=%v calls=%d", err, scheduler.calls)
	}
}

func TestScanControllerUsesTheSchedulersSingleWriterQueue(t *testing.T) {
	scanner := &queueProbeScanner{started: make(chan agent.ScanJob, 2), releaseRecent: make(chan struct{})}
	scheduler, err := agent.NewScheduler(agent.SchedulerConfig{Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := scheduler.Start(ctx); err != nil {
		t.Fatal(err)
	}
	assertStartedMode(t, scanner.started, usage.ScanModeScan)
	controller, err := NewScanController(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	result, err := controller.Submit(ctx, usage.ScanRequest{Mode: usage.ScanModeRebuildIndex})
	if err != nil || result.State != string(agent.ScanStateQueued) {
		t.Fatalf("queued rebuild = %#v, err=%v", result, err)
	}
	close(scanner.releaseRecent)
	assertStartedMode(t, scanner.started, usage.ScanModeRebuildIndex)
	if _, err := scheduler.Wait(ctx, result.QueueToken); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestScanControllerRejectsNilScheduler(t *testing.T) {
	if _, err := NewScanController(nil); err == nil {
		t.Fatal("NewScanController(nil) succeeded")
	}
}

func TestCollectorCoordinatorWiresBackfillSpaceGuardAndResumes(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	free := uint64(124)
	store := &recordingIngestStore{}
	source := newScanningCollector(t, now.AddDate(0, 0, -100))
	scanner := guardedScanner(t, guardedScannerConfig{store: store, source: source, now: now, free: &free})
	job := agent.ScanJob{Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
		Trigger: agent.TriggerScheduled, History: agent.HistoryBackfill, BackfillDays: 90,
	}}
	if _, err := scanner.Scan(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	paused := len(store.gaps) == 1 && strings.HasPrefix(store.gaps[0].Reason, collector.GapReasonBackfillLowSpace)
	if source.scanCalls != 0 || !paused || !store.gaps[0].Recoverable || store.gaps[0].Action == "" {
		t.Fatalf("low-space scan=%d gaps=%#v", source.scanCalls, store.gaps)
	}
	free = 125
	if _, err := scanner.Scan(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if source.scanCalls != 1 || store.ingests != 1 {
		t.Fatalf("resumed scan=%d ingests=%d", source.scanCalls, store.ingests)
	}
}

func TestCollectorCoordinatorDoesNotPauseRecentForLowSpace(t *testing.T) {
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)
	free := uint64(0)
	store := &recordingIngestStore{}
	source := newScanningCollector(t, now.Add(-time.Hour))
	scanner := guardedScanner(t, guardedScannerConfig{store: store, source: source, now: now, free: &free})
	_, err := scanner.Scan(context.Background(), agent.ScanJob{
		Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
			Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90,
		},
	})
	if err != nil || source.scanCalls != 1 || store.ingests != 1 || len(store.gaps) != 0 {
		t.Fatalf("recent err=%v scan=%d ingests=%d gaps=%#v", err, source.scanCalls, store.ingests, store.gaps)
	}
}

func TestCollectorCoordinatorRequiresBackfillGuard(t *testing.T) {
	coordinator := CollectorCoordinator{Store: &recordingIngestStore{}}
	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings(), nil); err == nil {
		t.Fatal("CollectorCoordinator.Run succeeded without low-space guard")
	}
}

type recordingScheduler struct {
	submission agent.ScanSubmission
	err        error
	calls      int
}

func (scheduler *recordingScheduler) SubmitManual(request usage.ScanRequest) (agent.ScanSubmission, error) {
	scheduler.calls++
	if scheduler.submission.Job.Request.Mode == "" {
		scheduler.submission.Job.Request = request
	}
	return scheduler.submission, scheduler.err
}

func (scheduler *recordingScheduler) Status(string) (agent.ScanSubmission, error) {
	return scheduler.submission, scheduler.err
}

func (scheduler *recordingScheduler) StopActive() bool { return false }

type queueProbeScanner struct {
	started       chan agent.ScanJob
	releaseRecent chan struct{}
}

func (scanner *queueProbeScanner) Scan(ctx context.Context, job agent.ScanJob) ([]usage.CollectReport, error) {
	scanner.started <- job
	if job.Metadata.History != agent.HistoryRecent {
		return nil, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-scanner.releaseRecent:
		return nil, nil
	}
}

func assertStartedMode(t *testing.T, started <-chan agent.ScanJob, mode usage.ScanMode) {
	t.Helper()
	select {
	case job := <-started:
		if job.Request.Mode != mode {
			t.Fatalf("started mode = %q, want %q", job.Request.Mode, mode)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %q scan", mode)
	}
}

type guardedScannerConfig struct {
	store  *recordingIngestStore
	source *scanningCollector
	now    time.Time
	free   *uint64
}

func guardedScanner(t *testing.T, config guardedScannerConfig) *Scanner {
	t.Helper()
	return mustScanner(t, ScannerConfig{
		Settings:    &fixedSettings{settings: usage.DefaultSettings()},
		Coordinator: CollectorCoordinator{Store: config.store, BackfillSpaceGuard: testSpaceGuard(config.free)},
		Collectors:  []collector.Collector{config.source}, IndexRebuilder: &recordingRebuilder{},
		Now: func() time.Time { return config.now },
	})
}

type scanningCollector struct {
	candidate collector.Candidate
	scanCalls int
}

func newScanningCollector(t *testing.T, modifiedAt time.Time) *scanningCollector {
	t.Helper()
	identity, err := collector.NewCandidateIdentity(usage.SourceCodex, modifiedAt.String())
	if err != nil {
		t.Fatal(err)
	}
	return &scanningCollector{candidate: collector.Candidate{
		Path: "/source.jsonl", Scope: "source", Identity: identity, Size: 100, ModifiedAt: modifiedAt,
	}}
}

func (source *scanningCollector) ID() string { return usage.SourceCodex }
func (source *scanningCollector) Discover(context.Context, usage.Settings) ([]collector.Candidate, error) {
	return []collector.Candidate{source.candidate}, nil
}
func (source *scanningCollector) Scan(context.Context, collector.Candidate, collector.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	source.scanCalls++
	// 带 checkpoint 让批次非空:空批会被零写入短路,测不到 ingest。
	checkpoint := usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: "source", Path: "/source.jsonl", Offset: 100}
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &checkpoint},
		usage.CollectReport{Status: usage.CollectStatusComplete}, nil
}

type recordingIngestStore struct {
	ingests int
	gaps    []usage.DataGap
}

func (store *recordingIngestStore) Ingest(context.Context, usage.IngestBatch) error {
	store.ingests++
	return nil
}
func (store *recordingIngestStore) LoadCheckpoint(context.Context, string, string) (usage.CollectorCheckpoint, bool, error) {
	return usage.CollectorCheckpoint{}, false, nil
}
func (store *recordingIngestStore) IsTombstoned(context.Context, string) (bool, error) {
	return false, nil
}
func (store *recordingIngestStore) RecordCollectorOutcome(_ context.Context, _ usage.CollectReport, _ usage.SourceHealth, gaps []usage.DataGap) error {
	store.gaps = append(store.gaps, gaps...)
	return nil
}

func testSpaceGuard(free *uint64) *collector.BackfillSpaceGuard {
	return &collector.BackfillSpaceGuard{
		UsageDataRoot: "/usage",
		DiskStat:      func(context.Context, string) (uint64, error) { return *free, nil },
		Estimator:     func(context.Context, collector.Candidate) (uint64, error) { return 100, nil },
	}
}
