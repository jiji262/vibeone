package app

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage"
	usageRuntime "cursor/internal/usage/runtime"
)

// 准备阶段失败时 RuntimeHealth 必须已经挂在 desktop 上,失败码不能丢。
func TestDesktopKeepsRuntimeHealthWhenRelayPreparationFails(t *testing.T) {
	desktop, err := newDesktopUsage(DesktopUsageConfig{}, desktopUsageDependencies{
		prepareRelay: func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
			return usageRuntime.RelayRealtimeComponents{}, errors.New("schema mismatch")
		},
	})
	if err == nil {
		t.Fatal("preparation failure must surface")
	}
	if desktop == nil || desktop.runtimeHealth == nil {
		t.Fatalf("desktop must keep its runtime health: %+v", desktop)
	}
	desktop.runtimeHealth.RecordRelayCaptureStartFailure()
	health := projectDesktopRuntimeHealth(usage.AgentHealth{}, desktop.runtimeHealth)
	if health.LastError != usageRuntime.RelayCaptureStartFailureCode {
		t.Fatalf("last error = %q", health.LastError)
	}
}

// 隔离统计即使没有失败码也要投影出去(现有实现在 LastError 为空时直接返回)。
// 桌面侧 health 有值时,这些值必须覆盖 base——不依赖失败码。
func TestProjectDesktopRuntimeHealthOverridesQuarantineFieldsWhenDesktopHasValues(t *testing.T) {
	health := usageRuntime.NewRuntimeHealth()
	health.RecordCaptureQuarantine(2, 8192)
	projected := projectDesktopRuntimeHealth(usage.AgentHealth{}, health)
	if projected.CaptureQuarantinedGroups != 2 || projected.CaptureQuarantinedBytes != 8192 {
		t.Fatalf("projected = %+v", projected)
	}
}

// 真正写隔离数值的是 agent 侧(publishQuarantineStats);桌面侧的 RuntimeHealth 在
// 生产里没有任何写入方,恒为零值。projectDesktopRuntimeHealth 不能用桌面侧的零值
// 把 agent 侧已经算好的非零 base 抹成 0——这是评审抓到的回归。
func TestProjectDesktopRuntimeHealthPreservesAgentQuarantineWhenDesktopHealthIsEmpty(t *testing.T) {
	base := usage.AgentHealth{
		CaptureQuarantinedGroups:     3,
		CaptureQuarantinedBytes:      65536,
		CaptureSpoolUnavailableSince: 1_700_000_000_000,
	}
	health := usageRuntime.NewRuntimeHealth()
	projected := projectDesktopRuntimeHealth(base, health)
	if projected.CaptureQuarantinedGroups != 3 || projected.CaptureQuarantinedBytes != 65536 ||
		projected.CaptureSpoolUnavailableSince != 1_700_000_000_000 {
		t.Fatalf("projected = %+v, want agent-side values preserved", projected)
	}
}

// 捕获启动失败要单独记一行带 cause 的日志,原文案常量不变。
func TestStartDesktopModelProxyLogsCaptureCause(t *testing.T) {
	var message string
	var cause error
	err := startDesktopModelProxy(context.Background(), desktopProxyStartConfig{
		startCapture:      func(context.Context) error { return errors.New("schema mismatch") },
		startProxy:        func() error { return nil },
		logCaptureFailure: func(text string) { message = text },
		logCaptureCause:   func(err error) { cause = err },
	})
	if err != nil {
		t.Fatal(err)
	}
	if message != desktopUsageCaptureFailureMessage || cause == nil {
		t.Fatalf("message = %q cause = %v", message, cause)
	}
}
