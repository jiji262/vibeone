package agent

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"cursor/internal/usage"
)

var scanTokenSequence atomic.Uint64

type scanEntry struct {
	submission ScanSubmission
	result     ScanResult
	err        error
	done       chan struct{}
	runCancel  context.CancelFunc
}

type scanCompletion struct {
	reports               []usage.CollectReport
	err                   error
	startedAt, finishedAt time.Time
}

// ScanQueue runs one job and retains coverage-aware, priority-ordered followups.
type ScanQueue struct {
	mu                      sync.Mutex
	ctx                     context.Context
	cancel                  context.CancelFunc
	scanner                 Scanner
	now                     func() time.Time
	running                 *scanEntry
	pending                 []*scanEntry
	entries                 map[string]*scanEntry
	completed, expiredOrder []string
	expired                 map[string]struct{}
	retention               int
	resultTTL               time.Duration
	closed                  bool
	wg                      sync.WaitGroup
	done                    chan struct{}
	waitOnce                sync.Once
}

func NewScanQueue(config ScanQueueConfig) (*ScanQueue, error) {
	if err := validateQueueConfig(&config); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(config.Context)
	queue := &ScanQueue{
		ctx: ctx, cancel: cancel, scanner: config.Scanner, now: config.Now,
		entries: make(map[string]*scanEntry), expired: make(map[string]struct{}),
		retention: config.CompletedRetention, resultTTL: config.ResultTTL, done: make(chan struct{}),
	}
	go queue.watchCancellation()
	return queue, nil
}

func (queue *ScanQueue) Submit(job ScanJob) (ScanSubmission, error) {
	job = normalizeScanJob(job)
	if err := validateScanJob(job); err != nil {
		return ScanSubmission{}, err
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.pruneLocked(queue.now().UTC())
	if queue.closed || queue.ctx.Err() != nil {
		return ScanSubmission{}, ErrScanQueueClosed
	}
	if entry := queue.coveringEntryLocked(job); entry != nil {
		return cloneSubmission(entry.submission), nil
	}
	if entry := queue.mergePendingLocked(job); entry != nil {
		return cloneSubmission(entry.submission), nil
	}
	entry := queue.newEntryLocked(job)
	if queue.running == nil {
		queue.startLocked(entry)
	} else {
		entry.submission.State = ScanStateQueued
		queue.pending = append(queue.pending, entry)
	}
	return cloneSubmission(entry.submission), nil
}

func (queue *ScanQueue) Status(queueToken string) (ScanSubmission, error) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.pruneLocked(queue.now().UTC())
	entry, err := queue.lookupLocked(queueToken)
	if err != nil {
		return ScanSubmission{}, err
	}
	return cloneSubmission(entry.submission), nil
}

func (queue *ScanQueue) Wait(ctx context.Context, queueToken string) (ScanResult, error) {
	queue.mu.Lock()
	queue.pruneLocked(queue.now().UTC())
	entry, lookupErr := queue.lookupLocked(queueToken)
	queue.mu.Unlock()
	if lookupErr != nil {
		return ScanResult{}, lookupErr
	}
	select {
	case <-ctx.Done():
		return ScanResult{}, ctx.Err()
	case <-entry.done:
		queue.mu.Lock()
		result, err := cloneScanResult(entry.result), entry.err
		queue.mu.Unlock()
		return result, err
	}
}

func (queue *ScanQueue) Shutdown(ctx context.Context) error {
	queue.mu.Lock()
	queue.beginShutdownLocked(context.Canceled)
	queue.mu.Unlock()
	return awaitDone(ctx, queue.done)
}

func (queue *ScanQueue) watchCancellation() {
	<-queue.ctx.Done()
	queue.mu.Lock()
	queue.beginShutdownLocked(queue.ctx.Err())
	queue.mu.Unlock()
}

func (queue *ScanQueue) beginShutdownLocked(err error) {
	if !queue.closed {
		queue.closed = true
		queue.cancel()
		queue.cancelPendingLocked(err)
	}
	queue.waitOnce.Do(func() { go queue.closeWhenStopped() })
}

func (queue *ScanQueue) closeWhenStopped() { queue.wg.Wait(); close(queue.done) }

func (queue *ScanQueue) coveringEntryLocked(job ScanJob) *scanEntry {
	if queue.running != nil && scanJobCovers(queue.running.submission.Job, job) {
		return queue.running
	}
	for _, entry := range queue.pending {
		if scanJobCovers(entry.submission.Job, job) {
			return entry
		}
	}
	return nil
}

func (queue *ScanQueue) mergePendingLocked(job ScanJob) *scanEntry {
	for _, entry := range queue.pending {
		if compatibleScanJobs(entry.submission.Job, job) {
			entry.submission.Job = mergeScanJobs(entry.submission.Job, job)
			return entry
		}
	}
	return nil
}

func (queue *ScanQueue) newEntryLocked(job ScanJob) *scanEntry {
	token := nextScanToken("queue")
	entry := &scanEntry{submission: ScanSubmission{QueueToken: token, Job: job}, done: make(chan struct{})}
	queue.entries[token] = entry
	return entry
}

func (queue *ScanQueue) startLocked(entry *scanEntry) {
	entry.submission.State = ScanStateRunning
	entry.submission.RunToken = nextScanToken("run")
	runCtx, runCancel := context.WithCancel(queue.ctx)
	entry.runCancel = runCancel
	queue.running = entry
	queue.wg.Add(1)
	go queue.execute(runCtx, entry)
}

// StopActive 是「暂停扫描」:取消正在跑的 run(扫描在候选边界即停,checkpoint 已落,
// 重新 Submit 即续跑)并清空排队任务。队列保持打开——继续 = 再提交一次。
func (queue *ScanQueue) StopActive() bool {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	stopped := false
	if queue.running != nil && queue.running.runCancel != nil {
		queue.running.runCancel()
		stopped = true
	}
	if len(queue.pending) > 0 {
		queue.cancelPendingLocked(context.Canceled)
		stopped = true
	}
	return stopped
}

func (queue *ScanQueue) execute(runCtx context.Context, entry *scanEntry) {
	defer queue.wg.Done()
	startedAt := queue.now().UTC()
	reports, err := queue.scanner.Scan(runCtx, cloneScanJob(entry.submission.Job))
	finishedAt := queue.now().UTC()
	queue.mu.Lock()
	queue.completeLocked(entry, scanCompletion{reports: reports, err: err, startedAt: startedAt, finishedAt: finishedAt})
	queue.running = nil
	if queue.ctx.Err() != nil {
		queue.beginShutdownLocked(queue.ctx.Err())
	}
	if !queue.closed {
		if next := queue.popPendingLocked(); next != nil {
			queue.startLocked(next)
		}
	}
	queue.mu.Unlock()
}

func (queue *ScanQueue) completeLocked(entry *scanEntry, completed scanCompletion) {
	entry.submission.State = ScanStateCompleted
	entry.submission.Failed = completed.err != nil
	entry.err = completed.err
	entry.result = ScanResult{ScanSubmission: entry.submission, Reports: cloneReports(completed.reports), StartedAt: completed.startedAt, FinishedAt: completed.finishedAt}
	if completed.err != nil {
		entry.result.Error = completed.err.Error()
	}
	close(entry.done)
	queue.completed = append(queue.completed, entry.submission.QueueToken)
	queue.pruneLocked(completed.finishedAt)
}

func (queue *ScanQueue) popPendingLocked() *scanEntry {
	if len(queue.pending) == 0 {
		return nil
	}
	best := 0
	for index := 1; index < len(queue.pending); index++ {
		if scanPriority(queue.pending[index].submission.Job) < scanPriority(queue.pending[best].submission.Job) {
			best = index
		}
	}
	entry := queue.pending[best]
	queue.pending = append(queue.pending[:best], queue.pending[best+1:]...)
	return entry
}

func scanPriority(job ScanJob) int {
	if job.Request.Mode == usage.ScanModeRebuildIndex {
		return 0
	}
	if job.Metadata.History == HistoryRecent {
		return 1
	}
	if job.Metadata.History == HistoryBackfill {
		return 3
	}
	return 2
}

func (queue *ScanQueue) cancelPendingLocked(err error) {
	now := queue.now().UTC()
	for _, entry := range queue.pending {
		queue.completeLocked(entry, scanCompletion{err: err, startedAt: now, finishedAt: now})
	}
	queue.pending = nil
}

func (queue *ScanQueue) pruneLocked(now time.Time) {
	cutoff := now.Add(-queue.resultTTL)
	kept := queue.completed[:0]
	for _, token := range queue.completed {
		entry := queue.entries[token]
		if entry != nil && entry.result.FinishedAt.After(cutoff) {
			kept = append(kept, token)
		} else if entry != nil {
			queue.expireLocked(token)
		}
	}
	queue.completed = kept
	for len(queue.completed) > queue.retention {
		queue.expireLocked(queue.completed[0])
		queue.completed = queue.completed[1:]
	}
}

func (queue *ScanQueue) expireLocked(token string) {
	delete(queue.entries, token)
	queue.expired[token] = struct{}{}
	queue.expiredOrder = append(queue.expiredOrder, token)
	for len(queue.expiredOrder) > queue.retention {
		delete(queue.expired, queue.expiredOrder[0])
		queue.expiredOrder = queue.expiredOrder[1:]
	}
}

func (queue *ScanQueue) lookupLocked(token string) (*scanEntry, error) {
	if entry := queue.entries[token]; entry != nil {
		return entry, nil
	}
	if _, found := queue.expired[token]; found {
		return nil, &ScanResultExpiredError{QueueToken: token}
	}
	return nil, fmt.Errorf("%w %q", ErrUnknownScanToken, token)
}

func nextScanToken(kind string) string {
	return fmt.Sprintf("scan-%s-%d", kind, scanTokenSequence.Add(1))
}
