package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

func TestDesktopUsageShutdownAfterCaptureStartFailure(t *testing.T) {
	desktop, hook, captured := desktopUsageForLifecycleTest(t)
	if _, err := desktop.BindUsageService(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	hook.startErr = errors.New("spool unavailable")
	if err := desktop.Start(context.Background()); err == nil {
		t.Fatal("capture start failure hidden")
	}
	if err := desktop.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() after failed start = %v", err)
	}
	if !reflect.DeepEqual(hook.calls, []string{"start"}) {
		t.Fatalf("failed capture shutdown calls = %v", hook.calls)
	}
	if err := (*captured).Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("event context error = %v", err)
	}
}

func TestDesktopUsageKeepsRelayWorkerHealth(t *testing.T) {
	fixture := newDesktopCompositionFixture(t)
	health := realtime.NewRelayWorkerHealth()
	deps := fixture.dependencies()
	deps.prepareRelay = func(config usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
		gapSink, ok := config.GapSink.(*usageRuntime.CaptureGapSink)
		if !ok || config.Health == nil || gapSink.Health() != config.Health {
			t.Fatal("desktop Relay preparation did not share gap health")
		}
		return usageRuntime.RelayRealtimeComponents{
			Queue: fixture.queue, Lease: fixture.lease, Hook: fixture.hook, Health: health,
			RuntimeHealth: config.Health,
		}, nil
	}
	desktop, err := newDesktopUsage(DesktopUsageConfig{}, deps)
	if err != nil {
		t.Fatal(err)
	}
	if desktop.RelayHealth() != health {
		t.Fatal("desktop discarded Relay worker health")
	}
	if desktop.RuntimeHealth() == nil {
		t.Fatal("desktop discarded persistent gap health")
	}
}

// prepareRelay 的注入 seam 不回填 RuntimeHealth 时(RelayRealtimeComponents 留零值),
// desktop 必须继续用 newDesktopUsage 早先建好的那份 health,而不是被成功路径的赋值
// 抹成 nil——那会打破"health 提前创建后必定非 nil"的不变式。
func TestDesktopUsageKeepsRuntimeHealthWhenPrepareRelayLeavesItUnset(t *testing.T) {
	fixture := newDesktopCompositionFixture(t)
	deps := fixture.dependencies()
	var seenHealth *usageRuntime.RuntimeHealth
	deps.prepareRelay = func(config usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
		seenHealth = config.Health
		return usageRuntime.RelayRealtimeComponents{
			Queue: fixture.queue, Lease: fixture.lease, Hook: fixture.hook,
			// RuntimeHealth 故意留空,模拟 seam 不回填的情况。
		}, nil
	}
	desktop, err := newDesktopUsage(DesktopUsageConfig{}, deps)
	if err != nil {
		t.Fatal(err)
	}
	if desktop.runtimeHealth == nil {
		t.Fatal("desktop lost the health created before prepareDesktopRelay")
	}
	if seenHealth == nil || desktop.runtimeHealth != seenHealth {
		t.Fatal("desktop runtime health diverged from the health handed to the prepareRelay seam")
	}
}
