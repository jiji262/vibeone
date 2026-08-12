package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestSchedulerStartsRecentScanThenSchedulesBackfill(t *testing.T) {
	scanner := newBlockingScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := scheduler.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first := scanner.waitCall(t, usage.ScanModeScan)
	assertScheduledJob(t, first, HistoryRecent)
	if initial.State != ScanStateRunning || ticker.duration() != 30*time.Minute {
		t.Fatalf("initial = %#v duration=%v", initial, ticker.duration())
	}
	ticker.tick()
	select {
	case unexpected := <-scanner.started:
		t.Fatalf("backfill started before recent completed: %#v", unexpected)
	case <-time.After(10 * time.Millisecond):
	}
	scanner.release(usage.ScanModeScan)
	mustWait(t, scheduler.queue, initial.QueueToken)
	second := scanner.waitCall(t, usage.ScanModeScan)
	assertScheduledJob(t, second, HistoryBackfill)
	shutdownScheduler(t, scheduler)
}

func TestSchedulerResetIntervalAndManualRebuild(t *testing.T) {
	scanner := newRecordingScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, Interval: time.Hour, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := scheduler.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	scanner.waitCall(t)
	if _, err := scheduler.Wait(context.Background(), initial.QueueToken); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.SetInterval(45 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if ticker.duration() != 45*time.Minute {
		t.Fatalf("reset duration = %v", ticker.duration())
	}
	manual, err := scheduler.SubmitManual(usage.ScanRequest{Mode: usage.ScanModeRebuildIndex})
	if err != nil {
		t.Fatal(err)
	}
	job := scanner.waitCall(t)
	if manual.State != ScanStateRunning || job.Metadata.Trigger != TriggerManual || job.Request.Mode != usage.ScanModeRebuildIndex {
		t.Fatalf("manual = %#v job=%#v", manual, job)
	}
	shutdownScheduler(t, scheduler)
}

func TestSchedulerShutdownStopsTicksAndRejectsSubmissions(t *testing.T) {
	scanner := newRecordingScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	scanner.waitCall(t)
	shutdownScheduler(t, scheduler)
	ticker.tick()
	if scanner.callCount() != 1 {
		t.Fatalf("calls after shutdown = %d", scanner.callCount())
	}
	if _, err := scheduler.SubmitManual(usage.ScanRequest{Mode: usage.ScanModeScan}); err == nil {
		t.Fatal("manual submission after shutdown succeeded")
	}
}

func TestSchedulerParentCancellationStopsTicker(t *testing.T) {
	scanner := newRecordingScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := scheduler.Start(ctx); err != nil {
		t.Fatal(err)
	}
	scanner.waitCall(t)
	cancel()
	deadline := time.Now().Add(time.Second)
	for !ticker.isStopped() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !ticker.isStopped() {
		t.Fatal("ticker remained active after parent cancellation")
	}
	shutdownScheduler(t, scheduler)
	if ticker.stopCalls() != 1 {
		t.Fatalf("ticker Stop calls = %d, want 1", ticker.stopCalls())
	}
}

func TestSchedulerCancelledStartCanRetry(t *testing.T) {
	scanner := newRecordingScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := scheduler.Start(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Start error = %v", err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatalf("retry Start: %v", err)
	}
	scanner.waitCall(t)
	shutdownScheduler(t, scheduler)
}

func TestScanMetadataDefinesRecentAndBackfillBoundary(t *testing.T) {
	now := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(0, 0, -usage.DefaultBackfillDays)
	recent := ScanMetadata{History: HistoryRecent, BackfillDays: usage.DefaultBackfillDays}
	backfill := ScanMetadata{History: HistoryBackfill, BackfillDays: usage.DefaultBackfillDays}
	if !recent.IncludesModifiedAt(cutoff, now) || backfill.IncludesModifiedAt(cutoff, now) {
		t.Fatal("cutoff must belong to recent history only")
	}
	older := cutoff.Add(-time.Nanosecond)
	if recent.IncludesModifiedAt(older, now) || !backfill.IncludesModifiedAt(older, now) {
		t.Fatal("older history must belong to backfill only")
	}
}

func assertScheduledJob(t *testing.T, job ScanJob, history HistoryPhase) {
	t.Helper()
	if job.Request.Mode != usage.ScanModeScan || job.Metadata.Trigger != TriggerScheduled || job.Metadata.History != history || job.Metadata.BackfillDays != usage.DefaultBackfillDays {
		t.Fatalf("scheduled job = %#v", job)
	}
}

type recordingScanner struct {
	mu      sync.Mutex
	calls   []ScanJob
	started chan ScanJob
}

func newRecordingScanner() *recordingScanner {
	return &recordingScanner{started: make(chan ScanJob, 8)}
}

func (scanner *recordingScanner) Scan(_ context.Context, job ScanJob) ([]usage.CollectReport, error) {
	scanner.mu.Lock()
	scanner.calls = append(scanner.calls, job)
	scanner.mu.Unlock()
	scanner.started <- job
	return []usage.CollectReport{{Status: usage.CollectStatusPartial}}, nil
}

func (scanner *recordingScanner) waitCall(t *testing.T) ScanJob {
	t.Helper()
	select {
	case job := <-scanner.started:
		return job
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for scheduled scan")
		return ScanJob{}
	}
}

func (scanner *recordingScanner) callCount() int {
	scanner.mu.Lock()
	defer scanner.mu.Unlock()
	return len(scanner.calls)
}

type manualTicker struct {
	mu              sync.Mutex
	ch              chan time.Time
	interval        time.Duration
	stopped         bool
	stops           int
	resetsAfterStop int
}

func newManualTicker() *manualTicker { return &manualTicker{ch: make(chan time.Time, 8)} }

func (ticker *manualTicker) factory(interval time.Duration) SchedulerTicker {
	ticker.Reset(interval)
	return ticker
}

func (ticker *manualTicker) Chan() <-chan time.Time { return ticker.ch }

func (ticker *manualTicker) Reset(interval time.Duration) {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	if ticker.stopped {
		ticker.resetsAfterStop++
	}
	ticker.interval = interval
}

func (ticker *manualTicker) Stop() {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	ticker.stopped = true
	ticker.stops++
}

func (ticker *manualTicker) tick() {
	ticker.mu.Lock()
	stopped := ticker.stopped
	ticker.mu.Unlock()
	if !stopped {
		ticker.ch <- time.Now()
	}
}

func (ticker *manualTicker) duration() time.Duration {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.interval
}

func (ticker *manualTicker) isStopped() bool {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.stopped
}

func (ticker *manualTicker) stopCalls() int {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.stops
}

func (ticker *manualTicker) resetAfterStopCount() int {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.resetsAfterStop
}

func shutdownScheduler(t *testing.T, scheduler *Scheduler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := scheduler.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}
