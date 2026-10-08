package app

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/backend/relay"
	"cursor/internal/bridge"
	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

var errDiagnosticsUsageNotReady = errors.New("usage service is not ready")

func loadProductionSourceTokens() (map[overlay.Source]string, error) {
	return loadProductionSourceTokensWith(otel.LoadOrCreateLocalToken, otel.DeriveSourceTokens)
}

func loadProductionSourceTokensWith(loadMaster func() (string, error),
	derive func(string) (map[overlay.Source]string, error)) (map[overlay.Source]string, error) {
	if loadMaster == nil || derive == nil {
		return nil, fmt.Errorf("production source token loader is not configured")
	}
	master, err := loadMaster()
	if err != nil {
		return nil, fmt.Errorf("load local OTLP master token: %w", err)
	}
	tokens, err := derive(master)
	if err != nil {
		return nil, fmt.Errorf("derive OTLP source tokens: %w", err)
	}
	return tokens, nil
}

// diagnosticsProxyOption 让诊断信息读用量 health:用量服务在窗口创建后才绑定,所以每次生成时再取。
func (desktop *DesktopUsage) diagnosticsProxyOption() bridge.ProxyServiceOption {
	return bridge.AttachDiagnosticsUsageHealth(func() (usage.Health, error) {
		service := desktop.UsageService()
		if service == nil {
			return usage.Health{}, errDiagnosticsUsageNotReady
		}
		return service.GetUsageHealth()
	})
}

func (desktop *DesktopUsage) RelayHealth() *realtime.RelayWorkerHealth {
	if desktop == nil {
		return nil
	}
	return desktop.relayHealth
}

func (desktop *DesktopUsage) RuntimeHealth() *usageRuntime.RuntimeHealth {
	if desktop == nil {
		return nil
	}
	return desktop.runtimeHealth
}

type desktopUsageHealthClient struct {
	bridge.UsageAgentClient
	health *usageRuntime.RuntimeHealth
}

func (client desktopUsageHealthClient) GetHealth(ctx context.Context) (usage.Health, error) {
	health, err := client.UsageAgentClient.GetHealth(ctx)
	if err != nil {
		return health, err
	}
	health.Agent = projectDesktopRuntimeHealth(health.Agent, client.health)
	return health, nil
}

func (desktop *DesktopUsage) healthClient() desktopUsageHealthClient {
	return desktopUsageHealthClient{UsageAgentClient: desktop.client, health: desktop.runtimeHealth}
}

// projectDesktopRuntimeHealth 把桌面侧(relay 捕获)的 RuntimeHealth 叠加到 agent 侧
// 已经算好的 base 上。base.CaptureQuarantinedGroups/Bytes/CaptureSpoolUnavailableSince
// 由 agent 侧的 publishQuarantineStats 写入,桌面侧的 RuntimeHealth 在生产里没有任何
// 写入方(RecordCaptureQuarantine 只有测试调用)——三个数值字段各自只在桌面侧非零时才
// 覆盖 base,否则原样保留 agent 侧的真值,避免用桌面侧恒为 0 的默认值把真值抹掉。
func projectDesktopRuntimeHealth(base usage.AgentHealth, health *usageRuntime.RuntimeHealth) usage.AgentHealth {
	local := health.Project(usage.AgentHealth{})
	if local.CaptureQuarantinedGroups != 0 {
		base.CaptureQuarantinedGroups = local.CaptureQuarantinedGroups
	}
	if local.CaptureQuarantinedBytes != 0 {
		base.CaptureQuarantinedBytes = local.CaptureQuarantinedBytes
	}
	if local.CaptureSpoolUnavailableSince != 0 {
		base.CaptureSpoolUnavailableSince = local.CaptureSpoolUnavailableSince
	}
	if local.LastError == "" {
		return base
	}
	base.LastError, base.Recoverable, base.Action = local.LastError, local.Recoverable, local.Action
	return base
}

func openDesktopRelaySequencer(name string) (usageRuntime.RelaySequencer, error) {
	return realtime.OpenProducerSequencer(name, realtime.DefaultSequenceLeaseSize)
}

func openDesktopRelaySpool() (usageRuntime.RelayDurableSpool, error) {
	return realtime.OpenCaptureSpool()
}

func relayLease(lease realtime.RelaySequenceLease) relay.UsageSequenceLease {
	return relay.UsageSequenceLease{ProducerID: lease.ProducerID, Start: lease.Start, End: lease.End}
}
