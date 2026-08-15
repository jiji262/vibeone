package agent

import (
	"context"
	"errors"
	"sync"

	"cursor/internal/usage"
)

var ErrSchedulerStopped = errors.New("usage scheduler is stopped")

type schedulerRuntime struct {
	queue   *ScanQueue
	ticker  SchedulerTicker
	initial ScanSubmission
}

type Scheduler struct {
	mu             sync.Mutex
	config         SchedulerConfig
	ctx            context.Context
	queue          *ScanQueue
	ticker         SchedulerTicker
	stopped        bool
	watchedRecent  map[string]struct{}
	wg             sync.WaitGroup
	done           chan struct{}
	waitOnce       sync.Once
	stopTickerOnce sync.Once
}

func (scheduler *Scheduler) Start(parent context.Context) (ScanSubmission, error) {
	if parent == nil {
		return ScanSubmission{}, errors.New("usage scheduler requires a context")
	}
	if err := parent.Err(); err != nil {
		return ScanSubmission{}, err
	}
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if scheduler.ctx != nil || scheduler.stopped {
		return ScanSubmission{}, errors.New("usage scheduler may only be started once")
	}
	runtime, err := scheduler.prepareRuntime(parent)
	if err != nil {
		return ScanSubmission{}, err
	}
	scheduler.ctx, scheduler.queue, scheduler.ticker = runtime.queue.ctx, runtime.queue, runtime.ticker
	scheduler.stopTickerOnce = sync.Once{}
	scheduler.wg.Add(1)
	go scheduler.loop()
	scheduler.watchRecentLocked(runtime.initial)
	return cloneSubmission(runtime.initial), nil
}

func (scheduler *Scheduler) prepareRuntime(parent context.Context) (schedulerRuntime, error) {
	queue, err := NewScanQueue(ScanQueueConfig{Context: parent, Scanner: scheduler.config.Scanner, Now: scheduler.config.Now})
	if err != nil {
		return schedulerRuntime{}, err
	}
	ticker := scheduler.config.TickerFactory(scheduler.config.Interval)
	if ticker == nil {
		scheduler.cleanupFailedRuntime(queue, nil)
		return schedulerRuntime{}, errors.New("usage scheduler ticker factory returned nil")
	}
	initial, err := queue.Submit(scheduler.scheduledJobLocked(HistoryRecent))
	if scheduler.config.afterInitialSubmit != nil {
		scheduler.config.afterInitialSubmit()
	}
	if err == nil {
		err = parent.Err()
	}
	if err != nil {
		scheduler.cleanupFailedRuntime(queue, ticker)
		return schedulerRuntime{}, err
	}
	return schedulerRuntime{queue: queue, ticker: ticker, initial: initial}, nil
}

func (scheduler *Scheduler) cleanupFailedRuntime(queue *ScanQueue, ticker SchedulerTicker) {
	if ticker != nil {
		ticker.Stop()
	}
	queue.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), scheduler.config.CleanupTimeout)
	defer cancel()
	_ = queue.Shutdown(ctx)
}

// StopActive 暂停当前扫描(取消 run + 清空排队),队列与定时器保持存活:
// 下个调度周期或用户手动提交都会正常续跑(增量语义,已扫候选被跳过)。
func (scheduler *Scheduler) StopActive() bool {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if !scheduler.activeLocked() {
		return false
	}
	return scheduler.queue.StopActive()
}

func (scheduler *Scheduler) SubmitManual(request usage.ScanRequest) (ScanSubmission, error) {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if !scheduler.activeLocked() {
		return ScanSubmission{}, ErrSchedulerStopped
	}
	job := ScanJob{Request: request, Metadata: ScanMetadata{Trigger: TriggerManual, BackfillDays: scheduler.config.BackfillDays}}
	return scheduler.queue.Submit(job)
}

func (scheduler *Scheduler) Status(queueToken string) (ScanSubmission, error) {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if scheduler.queue == nil {
		return ScanSubmission{}, ErrSchedulerStopped
	}
	return scheduler.queue.Status(queueToken)
}

func (scheduler *Scheduler) Wait(ctx context.Context, queueToken string) (ScanResult, error) {
	scheduler.mu.Lock()
	queue := scheduler.queue
	scheduler.mu.Unlock()
	if queue == nil {
		return ScanResult{}, ErrSchedulerStopped
	}
	return queue.Wait(ctx, queueToken)
}

func (scheduler *Scheduler) Shutdown(ctx context.Context) error {
	scheduler.mu.Lock()
	if !scheduler.stopped {
		scheduler.stopped = true
		if scheduler.queue != nil {
			scheduler.queue.cancel()
		}
		scheduler.stopTickerLocked()
	}
	queue := scheduler.queue
	scheduler.waitOnce.Do(func() { go scheduler.closeWhenStopped() })
	scheduler.mu.Unlock()
	if err := awaitDone(ctx, scheduler.done); err != nil {
		return err
	}
	if queue != nil {
		return queue.Shutdown(ctx)
	}
	return nil
}

func (scheduler *Scheduler) closeWhenStopped() { scheduler.wg.Wait(); close(scheduler.done) }

func (scheduler *Scheduler) loop() {
	defer scheduler.wg.Done()
	for {
		select {
		case <-scheduler.ctx.Done():
			scheduler.mu.Lock()
			scheduler.stopTickerLocked()
			scheduler.mu.Unlock()
			return
		case <-scheduler.ticker.Chan():
			scheduler.submitRecent()
		}
	}
}

func (scheduler *Scheduler) submitRecent() {
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	if !scheduler.activeLocked() {
		return
	}
	submission, err := scheduler.queue.Submit(scheduler.scheduledJobLocked(HistoryRecent))
	if err == nil {
		scheduler.watchRecentLocked(submission)
	}
}

func (scheduler *Scheduler) watchRecentLocked(submission ScanSubmission) {
	if _, found := scheduler.watchedRecent[submission.QueueToken]; found {
		return
	}
	scheduler.watchedRecent[submission.QueueToken] = struct{}{}
	scheduler.wg.Add(1)
	go scheduler.watchRecent(submission.QueueToken)
}

func (scheduler *Scheduler) watchRecent(queueToken string) {
	defer scheduler.wg.Done()
	result, err := scheduler.queue.Wait(scheduler.ctx, queueToken)
	scheduler.mu.Lock()
	defer scheduler.mu.Unlock()
	delete(scheduler.watchedRecent, queueToken)
	if !scheduler.activeLocked() || !recentAllowsBackfill(result, err) {
		return
	}
	backfill := scheduler.scheduledJobLocked(HistoryBackfill)
	backfill.Request.SourceIDs = append([]string(nil), result.Job.Request.SourceIDs...)
	backfill.Metadata.BackfillDays = result.Job.Metadata.BackfillDays
	_, _ = scheduler.queue.Submit(backfill)
}

func recentAllowsBackfill(result ScanResult, err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	recoverablePartial := false
	for _, report := range result.Reports {
		switch report.Status {
		case usage.CollectStatusComplete, usage.CollectStatusSkipped:
		case usage.CollectStatusPartial:
			if !report.Recoverable {
				return false
			}
			recoverablePartial = true
		default:
			return false
		}
	}
	return err == nil || recoverablePartial
}

func (scheduler *Scheduler) activeLocked() bool {
	return scheduler.ctx != nil && !scheduler.stopped && scheduler.ctx.Err() == nil
}

func (scheduler *Scheduler) scheduledJobLocked(history HistoryPhase) ScanJob {
	return ScanJob{
		Request:  usage.ScanRequest{Mode: usage.ScanModeScan},
		Metadata: ScanMetadata{Trigger: TriggerScheduled, History: history, BackfillDays: scheduler.config.BackfillDays},
	}
}
