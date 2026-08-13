package app

import (
	"context"
	"fmt"

	"cursor/internal/backend/relay"
	"cursor/internal/bridge"
	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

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

func projectDesktopRuntimeHealth(base usage.AgentHealth, health *usageRuntime.RuntimeHealth) usage.AgentHealth {
	local := health.Project(usage.AgentHealth{})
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
