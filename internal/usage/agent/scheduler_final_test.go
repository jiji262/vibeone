package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestSchedulerAlwaysRunsRecentAndDefersBackfillAfterSuccess(t *testing.T) {
	scanner := newControlledScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	initial := scanner.next(t)
	assertScheduledJob(t, initial.job, HistoryRecent)
	ticker.tick()
	scanner.assertIdle(t)
	initial.finish(usage.CollectStatusComplete, nil)
	backfill := scanner.next(t)
	assertScheduledJob(t, backfill.job, HistoryBackfill)
	backfill.finish(usage.CollectStatusComplete, nil)
	ticker.tick()
	recent := scanner.next(t)
	assertScheduledJob(t, recent.job, HistoryRecent)
	recent.finish(usage.CollectStatusPartial, nil)
	scanner.assertIdle(t)
	ticker.tick()
	retry := scanner.next(t)
	assertScheduledJob(t, retry.job, HistoryRecent)
	retry.finish(usage.CollectStatusFailed, errors.New("scan failed"))
	scanner.assertIdle(t)
	ticker.tick()
	success := scanner.next(t)
	success.finish(usage.CollectStatusComplete, nil)
	deferred := scanner.next(t)
	assertScheduledJob(t, deferred.job, HistoryBackfill)
	deferred.finish(usage.CollectStatusComplete, nil)
	shutdownScheduler(t, scheduler)
}

func TestSchedulerReconfigureAtomicallyUpdatesIntervalAndCoverage(t *testing.T) {
	scanner := newControlledScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Reconfigure(ScheduleSettings{Interval: 45 * time.Minute, BackfillDays: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := scanner.next(t)
	if ticker.duration() != 45*time.Minute || first.job.Metadata.BackfillDays != 7 {
		t.Fatalf("initial runtime config: duration=%v job=%#v", ticker.duration(), first.job)
	}
	first.finish(usage.CollectStatusPartial, nil)
	if err := scheduler.Reconfigure(ScheduleSettings{Interval: time.Hour, BackfillDays: 14}); err != nil {
		t.Fatal(err)
	}
	ticker.tick()
	second := scanner.next(t)
	if ticker.duration() != time.Hour || second.job.Metadata.BackfillDays != 14 {
		t.Fatalf("updated runtime config: duration=%v job=%#v", ticker.duration(), second.job)
	}
	second.finish(usage.CollectStatusPartial, nil)
	if err := scheduler.Reconfigure(ScheduleSettings{Interval: 0, BackfillDays: 99}); err == nil {
		t.Fatal("invalid reconfigure succeeded")
	}
	if scheduler.config.Interval != time.Hour || scheduler.config.BackfillDays != 14 {
		t.Fatalf("invalid update was partially applied: %#v", scheduler.config)
	}
	shutdownScheduler(t, scheduler)
}

func TestSchedulerBackfillInheritsCompletedRecentBoundary(t *testing.T) {
	scanner := newControlledScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{
		Scanner: scanner, BackfillDays: 90, TickerFactory: ticker.factory,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	recent := scanner.next(t)
	if err := scheduler.Reconfigure(ScheduleSettings{Interval: time.Hour, BackfillDays: 120}); err != nil {
		t.Fatal(err)
	}
	recent.finish(usage.CollectStatusComplete, nil)
	backfill := scanner.next(t)
	if backfill.job.Metadata.BackfillDays != 90 {
		t.Fatalf("backfill boundary = %d, want completed recent boundary 90", backfill.job.Metadata.BackfillDays)
	}
	backfill.finish(usage.CollectStatusComplete, nil)
	ticker.tick()
	nextRecent := scanner.next(t)
	if nextRecent.job.Metadata.BackfillDays != 120 {
		t.Fatalf("next recent boundary = %d, want updated 120", nextRecent.job.Metadata.BackfillDays)
	}
	nextRecent.finish(usage.CollectStatusPartial, nil)
	shutdownScheduler(t, scheduler)
}

func TestSchedulerCancelAndReconfigureNeverResetStoppedTicker(t *testing.T) {
	for iteration := 0; iteration < 100; iteration++ {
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
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); <-start; cancel() }()
		go func() {
			defer wg.Done()
			<-start
			_ = scheduler.Reconfigure(ScheduleSettings{Interval: time.Hour, BackfillDays: 30})
		}()
		close(start)
		wg.Wait()
		shutdownScheduler(t, scheduler)
		if ticker.resetAfterStopCount() != 0 {
			t.Fatalf("iteration %d reset a stopped ticker", iteration)
		}
	}
}

func TestSchedulerReconfigureAfterShutdownReturnsStopped(t *testing.T) {
	scanner := newRecordingScanner()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	scanner.waitCall(t)
	shutdownScheduler(t, scheduler)
	if err := scheduler.Reconfigure(ScheduleSettings{Interval: time.Hour, BackfillDays: 21}); !errors.Is(err, ErrSchedulerStopped) {
		t.Fatalf("Reconfigure() error = %v", err)
	}
}

func TestSchedulerCancelledAfterSubmitUsesBoundedCleanupAndCanRetry(t *testing.T) {
	scanner := &stubbornSequenceScanner{started: make(chan chan struct{}, 4)}
	parent, cancelParent := context.WithCancel(context.Background())
	scheduler, err := NewScheduler(SchedulerConfig{
		Scanner: scanner, CleanupTimeout: 5 * time.Millisecond,
		afterInitialSubmit: cancelParent,
	})
	if err != nil {
		t.Fatal(err)
	}
	startedAt := time.Now()
	if _, err := scheduler.Start(parent); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel-after-submit error = %v", err)
	}
	if elapsed := time.Since(startedAt); elapsed > 200*time.Millisecond {
		t.Fatalf("cancel-after-submit cleanup took %v", elapsed)
	}
	close(<-scanner.started)
	retry, err := scheduler.Start(context.Background())
	if err != nil {
		t.Fatalf("retry Start: %v", err)
	}
	close(<-scanner.started)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := scheduler.Wait(ctx, retry.QueueToken); err != nil {
		t.Fatal(err)
	}
	shutdownScheduler(t, scheduler)
}

type controlledOutcome struct {
	reports []usage.CollectReport
	err     error
}

type controlledCall struct {
	job    ScanJob
	result chan controlledOutcome
}

func (call controlledCall) finish(status usage.CollectStatus, err error) {
	call.finishReport(usage.CollectReport{Status: status}, err)
}

func (call controlledCall) finishReport(report usage.CollectReport, err error) {
	call.result <- controlledOutcome{reports: []usage.CollectReport{report}, err: err}
}

type controlledScanner struct{ started chan controlledCall }

func newControlledScanner() *controlledScanner {
	return &controlledScanner{started: make(chan controlledCall, 16)}
}

func (scanner *controlledScanner) Scan(ctx context.Context, job ScanJob) ([]usage.CollectReport, error) {
	call := controlledCall{job: job, result: make(chan controlledOutcome, 1)}
	scanner.started <- call
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case outcome := <-call.result:
		return outcome.reports, outcome.err
	}
}

func (scanner *controlledScanner) next(t *testing.T) controlledCall {
	t.Helper()
	select {
	case call := <-scanner.started:
		return call
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for scanner call")
		return controlledCall{}
	}
}

func (scanner *controlledScanner) assertIdle(t *testing.T) {
	t.Helper()
	select {
	case call := <-scanner.started:
		t.Fatalf("unexpected scanner call: %#v", call.job)
	case <-time.After(10 * time.Millisecond):
	}
}

type stubbornSequenceScanner struct{ started chan chan struct{} }

func (scanner *stubbornSequenceScanner) Scan(context.Context, ScanJob) ([]usage.CollectReport, error) {
	release := make(chan struct{})
	scanner.started <- release
	<-release
	return []usage.CollectReport{{Status: usage.CollectStatusPartial}}, nil
}
