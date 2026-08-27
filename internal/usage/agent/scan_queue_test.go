package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestScanQueueCoalescesRunningMode(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	job := scanJob(usage.ScanModeScan, HistoryRecent)
	job.Request.SourceIDs = []string{usage.SourceClaude}
	first := mustSubmit(t, queue, job)
	job.Request.SourceIDs[0] = usage.SourceCodex
	first.Job.Request.SourceIDs[0] = usage.SourceCodex
	status, err := queue.Status(first.QueueToken)
	if err != nil || status.Job.Request.SourceIDs[0] != usage.SourceClaude {
		t.Fatalf("submission mutated queue state: %#v, %v", status, err)
	}
	status.Job.Request.SourceIDs[0] = usage.SourceCodex
	status, _ = queue.Status(first.QueueToken)
	if status.Job.Request.SourceIDs[0] != usage.SourceClaude {
		t.Fatalf("status returned mutable queue state: %#v", status)
	}
	covered := scanJob(usage.ScanModeScan, HistoryRecent)
	covered.Request.SourceIDs = []string{usage.SourceClaude}
	second := mustSubmit(t, queue, covered)
	if first.State != ScanStateRunning || second.State != ScanStateRunning {
		t.Fatalf("states = %q, %q, want running", first.State, second.State)
	}
	if first.QueueToken != second.QueueToken || first.RunToken != second.RunToken {
		t.Fatalf("coalesced tokens differ: %#v %#v", first, second)
	}
	scanner.waitCall(t, usage.ScanModeScan)
	scanner.release(usage.ScanModeScan)
	firstResult := mustWait(t, queue, first.QueueToken)
	secondResult := mustWait(t, queue, second.QueueToken)
	if firstResult.QueueToken != secondResult.QueueToken || scanner.callsFor(usage.ScanModeScan) != 1 {
		t.Fatalf("result was not shared: %#v %#v calls=%d", firstResult, secondResult, scanner.callsFor(usage.ScanModeScan))
	}
	shutdownQueue(t, queue)
}

func TestScanQueueRunsScanAfterRebuildAndCoalescesIt(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	running := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	queued := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	duplicate := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	if queued.State != ScanStateQueued || queued.QueueToken != duplicate.QueueToken {
		t.Fatalf("scan was not coalesced behind rebuild: %#v %#v", queued, duplicate)
	}
	scanner.release(usage.ScanModeRebuildIndex)
	mustWait(t, queue, running.QueueToken)
	scanner.waitCall(t, usage.ScanModeScan)
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, queued.QueueToken)
	if scanner.callsFor(usage.ScanModeScan) != 1 {
		t.Fatalf("scan calls = %d, want 1", scanner.callsFor(usage.ScanModeScan))
	}
	shutdownQueue(t, queue)
}

func TestScanQueueRunsOnePendingRebuildAfterScan(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	running := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	scanner.waitCall(t, usage.ScanModeScan)
	queued := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	duplicate := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	if queued.State != ScanStateQueued || queued.RunToken != "" {
		t.Fatalf("queued rebuild = %#v", queued)
	}
	if queued.QueueToken != duplicate.QueueToken {
		t.Fatalf("duplicate rebuild token = %q, want %q", duplicate.QueueToken, queued.QueueToken)
	}
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, running.QueueToken)
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	status, err := queue.Status(queued.QueueToken)
	if err != nil || status.State != ScanStateRunning || status.RunToken == "" {
		t.Fatalf("promoted rebuild = %#v, %v", status, err)
	}
	scanner.release(usage.ScanModeRebuildIndex)
	firstResult := mustWait(t, queue, queued.QueueToken)
	secondResult := mustWait(t, queue, duplicate.QueueToken)
	if firstResult.Failed || secondResult.Failed || firstResult.RunToken != secondResult.RunToken || scanner.callsFor(usage.ScanModeRebuildIndex) != 1 {
		t.Fatalf("rebuild result was not shared: %#v %#v", firstResult, secondResult)
	}
	shutdownQueue(t, queue)
}

func TestScanQueueParentCancellationCancelsRunningAndPending(t *testing.T) {
	scanner := newBlockingScanner()
	parent, cancel := context.WithCancel(context.Background())
	queue, err := NewScanQueue(ScanQueueConfig{Context: parent, Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	running := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	scanner.waitCall(t, usage.ScanModeScan)
	queued := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	cancel()
	for _, token := range []string{running.QueueToken, queued.QueueToken} {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		result, err := queue.Wait(ctx, token)
		stop()
		if !errors.Is(err, context.Canceled) || result.State != ScanStateCompleted || !result.Failed {
			t.Fatalf("shutdown result %q = %#v, %v", token, result, err)
		}
	}
	if scanner.callsFor(usage.ScanModeRebuildIndex) != 0 {
		t.Fatalf("pending rebuild ran after parent cancellation")
	}
	shutdownQueue(t, queue)
}

func TestScanQueueShutdownReusesCompletionChannel(t *testing.T) {
	scanner := &stubbornScanner{started: make(chan struct{}), release: make(chan struct{})}
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	<-scanner.started
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := queue.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first shutdown error = %v", err)
	}
	close(scanner.release)
	shutdownQueue(t, queue)
	shutdownQueue(t, queue)
}

type stubbornScanner struct{ started, release chan struct{} }

func (scanner *stubbornScanner) Scan(context.Context, ScanJob) ([]usage.CollectReport, error) {
	close(scanner.started)
	<-scanner.release
	return nil, nil
}

type blockingScanner struct {
	mu       sync.Mutex
	calls    []ScanJob
	started  chan ScanJob
	releases map[usage.ScanMode]chan struct{}
}

func newBlockingScanner() *blockingScanner {
	return &blockingScanner{started: make(chan ScanJob, 8), releases: map[usage.ScanMode]chan struct{}{}}
}

func (scanner *blockingScanner) Scan(ctx context.Context, job ScanJob) ([]usage.CollectReport, error) {
	scanner.mu.Lock()
	scanner.calls = append(scanner.calls, job)
	release := scanner.releases[job.Request.Mode]
	if release == nil {
		release = make(chan struct{})
		scanner.releases[job.Request.Mode] = release
	}
	scanner.mu.Unlock()
	scanner.started <- job
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-release:
		return []usage.CollectReport{{SourceID: "test", Status: usage.CollectStatusComplete}}, nil
	}
}

func (scanner *blockingScanner) waitCall(t *testing.T, mode usage.ScanMode) ScanJob {
	t.Helper()
	select {
	case job := <-scanner.started:
		if job.Request.Mode != mode {
			t.Fatalf("mode = %q, want %q", job.Request.Mode, mode)
		}
		return job
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %q scan", mode)
		return ScanJob{}
	}
}

func (scanner *blockingScanner) release(mode usage.ScanMode) {
	scanner.mu.Lock()
	defer scanner.mu.Unlock()
	if release := scanner.releases[mode]; release != nil {
		close(release)
	}
}

func (scanner *blockingScanner) callsFor(mode usage.ScanMode) int {
	scanner.mu.Lock()
	defer scanner.mu.Unlock()
	count := 0
	for _, call := range scanner.calls {
		if call.Request.Mode == mode {
			count++
		}
	}
	return count
}

func scanJob(mode usage.ScanMode, history HistoryPhase) ScanJob {
	return ScanJob{Request: usage.ScanRequest{Mode: mode}, Metadata: ScanMetadata{Trigger: TriggerManual, History: history, BackfillDays: usage.DefaultBackfillDays}}
}

func mustSubmit(t *testing.T, queue *ScanQueue, job ScanJob) ScanSubmission {
	t.Helper()
	submission, err := queue.Submit(job)
	if err != nil {
		t.Fatal(err)
	}
	return submission
}

func mustWait(t *testing.T, queue *ScanQueue, token string) ScanResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := queue.Wait(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func shutdownQueue(t *testing.T, queue *ScanQueue) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := queue.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}
