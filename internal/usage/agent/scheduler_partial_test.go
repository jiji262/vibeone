package agent

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage"
)

func TestSchedulerRecoverablePartialQueuesOneLowPriorityBackfill(t *testing.T) {
	scanner := newControlledScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := scheduler.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	recent := scanner.next(t)
	for index := 0; index < 3; index++ {
		ticker.tick()
	}
	scanner.assertIdle(t)
	recent.finishReport(usage.CollectReport{
		Status: usage.CollectStatusPartial, Recoverable: true,
	}, errors.New("one active line is incomplete"))
	backfill := scanner.next(t)
	assertScheduledJob(t, backfill.job, HistoryBackfill)
	result, waitErr := scheduler.Wait(context.Background(), initial.QueueToken)
	if waitErr == nil || len(result.Reports) != 1 || !result.Reports[0].Recoverable {
		t.Fatalf("recoverable partial result was not retained: %#v, %v", result, waitErr)
	}
	for index := 0; index < 3; index++ {
		ticker.tick()
	}
	scanner.assertIdle(t)
	backfill.finish(usage.CollectStatusComplete, nil)
	nextRecent := scanner.next(t)
	assertScheduledJob(t, nextRecent.job, HistoryRecent)
	for index := 0; index < 3; index++ {
		ticker.tick()
	}
	scanner.assertIdle(t)
	nextRecent.finishReport(usage.CollectReport{
		Status: usage.CollectStatusPartial, Recoverable: true,
	}, errors.New("one corrupt historical candidate"))
	nextBackfill := scanner.next(t)
	assertScheduledJob(t, nextBackfill.job, HistoryBackfill)
	scanner.assertIdle(t)
	nextBackfill.finish(usage.CollectStatusComplete, nil)
	shutdownScheduler(t, scheduler)
}

func TestSchedulerFatalRecentResultsBlockBackfillButNextTickRetries(t *testing.T) {
	scanner := newControlledScanner()
	ticker := newManualTicker()
	scheduler, err := NewScheduler(SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	globalFailure := scanner.next(t)
	globalFailure.finish(usage.CollectStatusComplete, errors.New("global store failure"))
	scanner.assertIdle(t)
	ticker.tick()
	contextFailure := scanner.next(t)
	assertScheduledJob(t, contextFailure.job, HistoryRecent)
	contextFailure.finishReport(usage.CollectReport{
		Status: usage.CollectStatusPartial, Recoverable: true,
	}, context.Canceled)
	scanner.assertIdle(t)
	ticker.tick()
	nonRecoverable := scanner.next(t)
	assertScheduledJob(t, nonRecoverable.job, HistoryRecent)
	nonRecoverable.finishReport(usage.CollectReport{
		Status: usage.CollectStatusPartial, Recoverable: false,
	}, nil)
	scanner.assertIdle(t)
	ticker.tick()
	retry := scanner.next(t)
	assertScheduledJob(t, retry.job, HistoryRecent)
	retry.finish(usage.CollectStatusPartial, nil)
	shutdownScheduler(t, scheduler)
}
