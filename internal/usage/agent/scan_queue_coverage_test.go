package agent

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestScanQueueUnionsUncoveredSourceFollowup(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	running := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	claude := scanJob(usage.ScanModeScan, HistoryRecent)
	claude.Request.SourceIDs = []string{usage.SourceClaude}
	pending := mustSubmit(t, queue, claude)
	codex := scanJob(usage.ScanModeScan, HistoryRecent)
	codex.Request.SourceIDs = []string{usage.SourceCodex}
	merged := mustSubmit(t, queue, codex)
	if pending.QueueToken != merged.QueueToken {
		t.Fatalf("source followups did not share token: %#v %#v", pending, merged)
	}
	status, err := queue.Status(pending.QueueToken)
	if err != nil || len(status.Job.Request.SourceIDs) != 2 {
		t.Fatalf("merged coverage = %#v, %v", status, err)
	}
	scanner.release(usage.ScanModeRebuildIndex)
	mustWait(t, queue, running.QueueToken)
	scanner.waitCall(t, usage.ScanModeScan)
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, pending.QueueToken)
	shutdownQueue(t, queue)
}

func TestScanQueuePrioritizesRebuildThenRecentOverBackfill(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	backfill := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryBackfill))
	scanner.waitCall(t, usage.ScanModeScan)
	recent := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	rebuild := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, backfill.QueueToken)
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	scanner.release(usage.ScanModeRebuildIndex)
	mustWait(t, queue, rebuild.QueueToken)
	job := scanner.waitCall(t, usage.ScanModeScan)
	if job.Metadata.History != HistoryRecent {
		t.Fatalf("job after rebuild = %#v", job)
	}
	mustWait(t, queue, recent.QueueToken)
	shutdownQueue(t, queue)
}

func TestScanQueueCoverageIncludesHistoryWindow(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{Context: context.Background(), Scanner: scanner})
	if err != nil {
		t.Fatal(err)
	}
	wide := scanJob(usage.ScanModeScan, HistoryRecent)
	wide.Metadata.BackfillDays = 90
	running := mustSubmit(t, queue, wide)
	scanner.waitCall(t, usage.ScanModeScan)
	narrow := scanJob(usage.ScanModeScan, HistoryRecent)
	narrow.Metadata.BackfillDays = 30
	covered := mustSubmit(t, queue, narrow)
	if running.QueueToken != covered.QueueToken {
		t.Fatalf("90-day recent did not cover 30-day recent")
	}
	broader := scanJob(usage.ScanModeScan, HistoryRecent)
	broader.Metadata.BackfillDays = 180
	followup := mustSubmit(t, queue, broader)
	if followup.State != ScanStateQueued || followup.QueueToken == running.QueueToken {
		t.Fatalf("broader coverage was swallowed: %#v", followup)
	}
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, running.QueueToken)
	scanner.waitCall(t, usage.ScanModeScan)
	mustWait(t, queue, followup.QueueToken)
	shutdownQueue(t, queue)
}

func assertNoScannerCall(t *testing.T, scanner *blockingScanner) {
	t.Helper()
	select {
	case job := <-scanner.started:
		t.Fatalf("unexpected scan: %#v", job)
	case <-time.After(10 * time.Millisecond):
	}
}
