package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

// 打不开 capture spool 时 Start 必须降级返回 nil,并在后台重试到成功;隔离统计
// 不在 Start 的同步路径上刷新(那会挡住启动),但降级期间必须能在健康状态里
// 观察到它——由 serve 的后台循环负责。
func TestRealtimeHookDegradesWhenSpoolCannotOpenAndRecovers(t *testing.T) {
	var attempts atomic.Int64
	spool := &captureSpoolStub{}
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenRetryInitial: time.Millisecond, OpenRetryMax: 5 * time.Millisecond,
		QuarantineStats: func() (realtime.QuarantineStats, error) {
			return realtime.QuarantineStats{Groups: 5, Bytes: 4096}, nil
		},
		OpenSpool: func() (CaptureReplaySpool, error) {
			if attempts.Add(1) < 3 {
				return nil, errors.New("schema mismatch")
			}
			return spool, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := hook.Start(ctx); err != nil {
		t.Fatalf("degraded start must not fail: %v", err)
	}
	if projected := health.Project(usage.AgentHealth{}); projected.LastError != "capture_spool_open_failed" ||
		projected.CaptureSpoolUnavailableSince == 0 {
		t.Fatalf("degraded health = %+v", projected)
	}
	sawQuarantineWhileDegraded := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		projected := health.Project(usage.AgentHealth{})
		if projected.CaptureSpoolUnavailableSince != 0 &&
			projected.CaptureQuarantinedGroups == 5 && projected.CaptureQuarantinedBytes == 4096 {
			sawQuarantineWhileDegraded = true
		}
		if projected.CaptureSpoolUnavailableSince == 0 && projected.LastError == "" {
			shutdownHook(t, hook)
			if !sawQuarantineWhileDegraded {
				t.Fatal("quarantine stats were never published while the capture spool was unavailable")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatalf("hook never recovered: %+v", health.Project(usage.AgentHealth{}))
}

// 退避等待期间 Shutdown 必须立即返回。
func TestRealtimeHookShutdownInterruptsOpenRetryBackoff(t *testing.T) {
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenRetryInitial: time.Minute, OpenRetryMax: time.Minute,
		OpenSpool: func() (CaptureReplaySpool, error) { return nil, errors.New("schema mismatch") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	shutdownHook(t, hook)
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("shutdown waited %s for the backoff", elapsed)
	}
}

// 隔离统计每轮刷新进健康状态。
func TestRealtimeHookPublishesQuarantineStats(t *testing.T) {
	health := NewRuntimeHealth()
	hook, err := NewRealtimeHook(RealtimeHookConfig{
		Ingest: &runtimeIngestStub{}, Evidence: runtimeEvidenceStub{}, Health: health,
		RetryInterval: time.Millisecond, OpenSpool: func() (CaptureReplaySpool, error) { return &captureSpoolStub{}, nil },
		QuarantineStats: func() (realtime.QuarantineStats, error) {
			return realtime.QuarantineStats{Groups: 3, Bytes: 9000}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if projected := health.Project(usage.AgentHealth{}); projected.CaptureQuarantinedGroups == 3 &&
			projected.CaptureQuarantinedBytes == 9000 {
			shutdownHook(t, hook)
			return
		}
		time.Sleep(time.Millisecond)
	}
	shutdownHook(t, hook)
	t.Fatal("quarantine stats never reached health")
}

// setCaptureSpoolUnavailable 传零值 time.Time 时必须写 0,不能写
// time.Time{}.UnixMilli()(-62135596800000)——那会破坏「0 = 可用」的语义。
func TestSetCaptureSpoolUnavailableZeroValueWritesZero(t *testing.T) {
	health := NewRuntimeHealth()
	health.setCaptureSpoolUnavailable(time.Time{})
	if got := health.Project(usage.AgentHealth{}).CaptureSpoolUnavailableSince; got != 0 {
		t.Fatalf("CaptureSpoolUnavailableSince = %d, want 0", got)
	}
}
