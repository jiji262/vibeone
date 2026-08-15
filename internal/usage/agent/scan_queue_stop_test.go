package agent

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

type stopTestScanner struct {
	started chan struct{}
	release chan struct{}
}

func (scanner *stopTestScanner) Scan(ctx context.Context, _ ScanJob) ([]usage.CollectReport, error) {
	close(scanner.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-scanner.release:
		return []usage.CollectReport{}, nil
	}
}

// 「暂停扫描」= 取消正在跑的 run(候选边界即停,checkpoint 已落,重新扫描即续跑),
// 并清空排队任务。队列本身必须保持可用——用户点「继续」就是再 Submit 一次。
func TestStopActiveCancelsTheRunWithoutClosingTheQueue(t *testing.T) {
	scanner := &stopTestScanner{started: make(chan struct{}), release: make(chan struct{})}
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner,
		Now: time.Now, CompletedRetention: 4, ResultTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Shutdown(context.Background()) })

	submission, err := queue.Submit(ScanJob{Request: usage.ScanRequest{SourceIDs: []string{}, Mode: usage.ScanModeScan},
		Metadata: ScanMetadata{Trigger: TriggerManual, History: HistoryRecent, BackfillDays: usage.DefaultBackfillDays}})
	if err != nil {
		t.Fatal(err)
	}
	<-scanner.started

	if stopped := queue.StopActive(); !stopped {
		t.Fatal("StopActive reported nothing running")
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := queue.Wait(waitCtx, submission.QueueToken); err == nil {
		t.Fatal("stopped run should complete with a cancellation error")
	}

	// 队列未关闭:继续扫描 = 再提交一次。
	scanner.started, scanner.release = make(chan struct{}), make(chan struct{})
	resumed, err := queue.Submit(ScanJob{Request: usage.ScanRequest{SourceIDs: []string{}, Mode: usage.ScanModeScan},
		Metadata: ScanMetadata{Trigger: TriggerManual, History: HistoryRecent, BackfillDays: usage.DefaultBackfillDays}})
	if err != nil {
		t.Fatalf("resume submit failed: %v", err)
	}
	<-scanner.started
	close(scanner.release)
	if _, err := queue.Wait(waitCtx, resumed.QueueToken); err != nil {
		t.Fatalf("resumed run failed: %v", err)
	}
}

func TestStopActiveWithNothingRunningIsANoop(t *testing.T) {
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(),
		Scanner: &stopTestScanner{started: make(chan struct{}), release: make(chan struct{})},
		Now:     time.Now, CompletedRetention: 4, ResultTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Shutdown(context.Background()) })
	if queue.StopActive() {
		t.Fatal("StopActive with an idle queue must report false")
	}
}
