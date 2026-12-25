package agent

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 第一次扫描的两轮:每一轮从提交起就算在扫,不用等到有进度;两轮都完了才算停。
func TestSchedulerReportsScanningThroughBothPasses(t *testing.T) {
	scanner := newControlledScanner()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: newManualTicker().factory})
	if err != nil {
		t.Fatal(err)
	}
	process := &InProcess{config: RunnerConfig{Scheduler: scheduler}}
	if process.Scanning() {
		t.Fatal("还没启动就说在扫")
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !process.Scanning() {
		t.Fatal("启动时就提交了第一轮,应该算在扫")
	}
	recent := scanner.next(t)
	assertScheduledJob(t, recent.job, HistoryRecent)
	recent.finish(usage.CollectStatusComplete, nil)
	backfill := scanner.next(t)
	assertScheduledJob(t, backfill.job, HistoryBackfill)
	if !process.Scanning() {
		t.Fatal("第二轮在跑,应该算在扫")
	}
	scheduler.mu.Lock()
	token := scheduler.queue.running.submission.QueueToken
	scheduler.mu.Unlock()
	backfill.finish(usage.CollectStatusComplete, nil)
	mustWait(t, scheduler.queue, token)
	for deadline := time.Now().Add(10 * time.Second); process.Scanning(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("都扫完了还说在扫")
		}
	}
	shutdownScheduler(t, scheduler)
}

func TestScanQueueIsActiveWhileJobsWait(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	if queue.Active() {
		t.Fatal("空队列不算在扫")
	}
	first := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	second := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	scanner.waitCall(t, usage.ScanModeScan)
	if !queue.Active() {
		t.Fatal("在跑的算在扫")
	}
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, first.QueueToken)
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	if !queue.Active() {
		t.Fatal("排在后面的接着跑,也算")
	}
	scanner.release(usage.ScanModeRebuildIndex)
	mustWait(t, queue, second.QueueToken)
	shutdownQueue(t, queue)
	if queue.Active() {
		t.Fatal("都完了还说在扫")
	}
}

// 不会报告扫描情况的调度器(测试替身、旧的装配)只当没在扫,不能崩。
func TestInProcessWithoutAScanningSchedulerIsIdle(t *testing.T) {
	for _, process := range []*InProcess{{}, {config: RunnerConfig{Scheduler: &schedulerStub{}}}} {
		if process.Scanning() {
			t.Fatal("没有调度器却说在扫")
		}
	}
}
