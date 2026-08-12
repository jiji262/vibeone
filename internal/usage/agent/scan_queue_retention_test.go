package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestScanQueueBoundsCompletedResultsAndReturnsTypedExpiry(t *testing.T) {
	const retention = 8
	queue, err := NewScanQueue(ScanQueueConfig{
		Context: context.Background(), Scanner: instantScanner{},
		CompletedRetention: retention, ResultTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := make([]string, 0, 64)
	for index := 0; index < 64; index++ {
		submission := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
		mustWait(t, queue, submission.QueueToken)
		tokens = append(tokens, submission.QueueToken)
	}
	queue.mu.Lock()
	entryCount, completedCount := len(queue.entries), len(queue.completed)
	queue.mu.Unlock()
	if entryCount > retention || completedCount > retention {
		t.Fatalf("retained entries=%d completed=%d, max=%d", entryCount, completedCount, retention)
	}
	_, err = queue.Status(tokens[len(tokens)-retention-1])
	var expired *ScanResultExpiredError
	if !errors.Is(err, ErrScanResultExpired) || !errors.As(err, &expired) {
		t.Fatalf("evicted token error = %T %v", err, err)
	}
	shutdownQueue(t, queue)
}

func TestScanQueueTTLExpiresCompletedResult(t *testing.T) {
	clock := &mutableClock{now: time.Date(2026, time.August, 9, 0, 0, 0, 0, time.UTC)}
	queue, err := NewScanQueue(ScanQueueConfig{
		Context: context.Background(), Scanner: instantScanner{}, Now: clock.Now,
		CompletedRetention: 4, ResultTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	submission := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	mustWait(t, queue, submission.QueueToken)
	clock.Advance(2 * time.Minute)
	if _, err := queue.Status(submission.QueueToken); !errors.Is(err, ErrScanResultExpired) {
		t.Fatalf("expired status error = %v", err)
	}
	shutdownQueue(t, queue)
}

func TestScanQueueRetentionNeverEvictsActiveEntries(t *testing.T) {
	scanner := newBlockingScanner()
	queue, err := NewScanQueue(ScanQueueConfig{
		Context: context.Background(), Scanner: scanner,
		CompletedRetention: 1, ResultTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	completed := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryRecent))
	scanner.waitCall(t, usage.ScanModeScan)
	scanner.release(usage.ScanModeScan)
	mustWait(t, queue, completed.QueueToken)
	running := mustSubmit(t, queue, scanJob(usage.ScanModeRebuildIndex, ""))
	scanner.waitCall(t, usage.ScanModeRebuildIndex)
	pending := mustSubmit(t, queue, scanJob(usage.ScanModeScan, HistoryBackfill))
	for _, token := range []string{running.QueueToken, pending.QueueToken} {
		if _, err := queue.Status(token); err != nil {
			t.Fatalf("active token %q was evicted: %v", token, err)
		}
	}
	scanner.release(usage.ScanModeRebuildIndex)
	scanner.waitCall(t, usage.ScanModeScan)
	shutdownQueue(t, queue)
}

type instantScanner struct{}

func (instantScanner) Scan(context.Context, ScanJob) ([]usage.CollectReport, error) {
	return []usage.CollectReport{{Status: usage.CollectStatusComplete}}, nil
}

type mutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *mutableClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *mutableClock) Advance(duration time.Duration) {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	clock.now = clock.now.Add(duration)
}
