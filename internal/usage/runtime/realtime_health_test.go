package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestRealtimeHookUsesExactSpoolPendingCount(t *testing.T) {
	spool := &pendingFailureSpool{pending: 3}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		OpenSpool: func() (CaptureReplaySpool, error) { return spool, nil }, RetryInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if health.Project(usage.AgentHealth{}).CaptureBacklog == 3 {
			shutdownHook(t, hook)
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatalf("capture backlog = %d, want exact pending count", health.Project(usage.AgentHealth{}).CaptureBacklog)
}

type pendingFailureSpool struct{ pending int64 }

func (spool *pendingFailureSpool) Replay(context.Context, func(context.Context, realtime.CaptureEnvelope) error) error {
	return errors.New("replay failed")
}
func (spool *pendingFailureSpool) AckEnvelope(realtime.CaptureEnvelope) error { return nil }
func (spool *pendingFailureSpool) Close() error                               { return nil }
func (spool *pendingFailureSpool) PendingCount() (int64, error)               { return spool.pending, nil }

func TestFanoutHookUsesExactSpoolPendingCount(t *testing.T) {
	spool := &pendingFanoutSpoolStub{pending: 4}
	health := NewRuntimeHealth()
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run:       func(ctx context.Context, _ otel.FanoutSpool) { <-ctx.Done() },
		Drain:     drainPendingFanoutSpool, Health: health,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := health.Project(usage.AgentHealth{}).FanoutBacklog; got != 4 {
		t.Fatalf("fanout backlog = %d, want exact pending count", got)
	}
	shutdownHook(t, hook)
}

type pendingFanoutSpoolStub struct {
	pending int64
	fanoutSpoolStub
}

func (spool *pendingFanoutSpoolStub) PendingCount() (int64, error) { return spool.pending, nil }

func drainPendingFanoutSpool(_ context.Context, spool otel.FanoutSpool) error {
	if pending, ok := spool.(*pendingFanoutSpoolStub); ok {
		pending.pending = 0
	}
	return nil
}

func TestFanoutHealthPollPreservesExactPendingCount(t *testing.T) {
	spool := &pendingFanoutSpoolStub{pending: 4}
	health := NewRuntimeHealth()
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run:       func(ctx context.Context, _ otel.FanoutSpool) { <-ctx.Done() },
		Drain:     drainPendingFanoutSpool, Health: health, HealthInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	health.RecordFanout(otel.FanoutHealthEvent{State: otel.FanoutRetry})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if health.Project(usage.AgentHealth{}).FanoutBacklog == 4 {
			shutdownHook(t, hook)
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatalf("fanout backlog = %d", health.Project(usage.AgentHealth{}).FanoutBacklog)
}
