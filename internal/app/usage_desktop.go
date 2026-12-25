package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"cursor/internal/backend/relay"
	"cursor/internal/bridge"
	"cursor/internal/client"
	"cursor/internal/updater"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

// DesktopUsageConfig contains the one production seam that must reserve the
// Relay producer lease before any request can enter the proxy.
type DesktopUsageConfig struct {
	OpenSequencer func(string) (usageRuntime.RelaySequencer, error)
}

type desktopUsageDependencies struct {
	defaultIPCPaths   func() (agent.IPCPaths, error)
	newClient         func(agent.ClientConfig) (*agent.Client, error)
	startUsageRuntime func(context.Context) (*agent.InProcess, error)
	newOverlayControl func() (agent.OverlayRestorer, bridge.UsageOverlayComposer, error)
	newCleanup        func(agent.OverlayRestorer) (*agent.Cleanup, error)
	prepareRelay      func(usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error)
	newObserver       func(*realtime.RelayQueue, relay.UsageSequenceLease) (*relay.UsageObserver, error)
	newUsageService   func(bridge.UsageServiceConfig) (*bridge.UsageService, error)
}

// DesktopUsage owns only desktop-side usage capture. The independently
// installed background agent is deliberately outside this lifecycle.
type DesktopUsage struct {
	client          bridge.UsageAgentClient
	usageRuntime    *inProcessUsageRuntime
	cleanup         *agent.Cleanup
	proxyOption     bridge.ProxyServiceOption
	relayHook       agent.LifecycleHook
	relayHealth     *realtime.RelayWorkerHealth
	runtimeHealth   *usageRuntime.RuntimeHealth
	reconcileAgent  func(context.Context) error
	newUsageService func(bridge.UsageServiceConfig) (*bridge.UsageService, error)
	newShare        func(context.Context) bridge.AnnualSharer

	mu           sync.Mutex
	usageService *bridge.UsageService
	eventsCancel context.CancelFunc
	share        bridge.AnnualSharer
	relayStarted bool
	shuttingDown bool
}

// NewDesktopUsage creates the IPC, cleanup, and Relay capture graph without
// connecting to the usage agent or starting any worker.
func NewDesktopUsage(config DesktopUsageConfig) (*DesktopUsage, error) {
	registerDesktopUsageQuarantineLogging()
	return newDesktopUsage(config, defaultDesktopUsageDependencies())
}

func newDesktopUsage(config DesktopUsageConfig, deps desktopUsageDependencies) (*DesktopUsage, error) {
	applyDesktopUsageDependencies(&deps)
	holder := newInProcessUsageRuntime(deps.startUsageRuntime)
	client := newInProcessUsageClient(holder)
	control, composer, err := deps.newOverlayControl()
	if err != nil {
		return nil, fmt.Errorf("create desktop usage overlay control: %w", err)
	}
	if composer == nil {
		return nil, fmt.Errorf("desktop usage overlay composer is required")
	}
	cleanup, err := deps.newCleanup(control)
	if err != nil {
		return nil, fmt.Errorf("create desktop usage cleanup: %w", err)
	}
	desktop := &DesktopUsage{
		client: client, usageRuntime: holder, cleanup: cleanup,
		reconcileAgent: func(ctx context.Context) error { return retireBackgroundAgent(ctx, cleanup) },
		proxyOption:    bridge.AttachUsageOverlay(composer), newUsageService: deps.newUsageService,
		newShare: newAnnualShare,
	}
	desktop.proxyOption = combineProxyOptions(desktop.proxyOption, desktop.diagnosticsProxyOption())
	health := usageRuntime.NewRuntimeHealth()
	desktop.runtimeHealth = health
	components, err := prepareDesktopRelay(config, deps, health)
	if err != nil {
		return desktop, err
	}
	observer, err := deps.newObserver(components.Queue, relayLease(components.Lease))
	if err != nil {
		return desktop, fmt.Errorf("create desktop Relay usage observer: %w", err)
	}
	desktop.relayHook = components.Hook
	desktop.relayHealth = components.Health
	desktop.proxyOption = combineProxyOptions(desktop.proxyOption, bridge.AttachUsageObserver(observer))
	return desktop, nil
}

func combineProxyOptions(options ...bridge.ProxyServiceOption) bridge.ProxyServiceOption {
	return func(service *client.ProxyService) {
		for _, option := range options {
			if option != nil {
				option(service)
			}
		}
	}
}

func prepareDesktopRelay(config DesktopUsageConfig, deps desktopUsageDependencies,
	health *usageRuntime.RuntimeHealth) (usageRuntime.RelayRealtimeComponents, error) {
	openSequencer := config.OpenSequencer
	if openSequencer == nil {
		openSequencer = openDesktopRelaySequencer
	}
	gapSink, err := usageRuntime.NewCaptureGapSinkWithHealth(openDesktopRelaySpool, health)
	if err != nil {
		return usageRuntime.RelayRealtimeComponents{}, fmt.Errorf("prepare desktop Relay gap sink: %w", err)
	}
	components, err := deps.prepareRelay(usageRuntime.RelayRealtimeConfig{
		OpenSequencer: openSequencer, GapSink: gapSink, Health: health,
	})
	if err != nil {
		return usageRuntime.RelayRealtimeComponents{}, fmt.Errorf("prepare desktop Relay usage capture: %w", err)
	}
	if components.Hook == nil {
		return usageRuntime.RelayRealtimeComponents{}, fmt.Errorf("desktop Relay usage hook is required")
	}
	return components, nil
}

func defaultDesktopUsageDependencies() desktopUsageDependencies {
	return desktopUsageDependencies{
		defaultIPCPaths:   agent.DefaultIPCPaths,
		newClient:         agent.NewClient,
		startUsageRuntime: startInProcessUsageRuntime,
		newOverlayControl: func() (agent.OverlayRestorer, bridge.UsageOverlayComposer, error) {
			tokens, err := loadProductionSourceTokens()
			if err != nil {
				return nil, nil, err
			}
			control, err := usageRuntime.NewProductionOverlayControl(tokens)
			if err != nil {
				return nil, nil, err
			}
			return control, control.Manager(), nil
		},
		newCleanup: agent.NewCleanup, prepareRelay: usageRuntime.PrepareRelayRealtime,
		newObserver: relay.NewUsageObserver, newUsageService: bridge.NewUsageService,
	}
}

func applyDesktopUsageDependencies(deps *desktopUsageDependencies) {
	defaults := defaultDesktopUsageDependencies()
	if deps.defaultIPCPaths == nil {
		deps.defaultIPCPaths = defaults.defaultIPCPaths
	}
	if deps.startUsageRuntime == nil {
		deps.startUsageRuntime = defaults.startUsageRuntime
	}
	if deps.newClient == nil {
		deps.newClient = defaults.newClient
	}
	if deps.newOverlayControl == nil {
		deps.newOverlayControl = defaults.newOverlayControl
	}
	if deps.newCleanup == nil {
		deps.newCleanup = defaults.newCleanup
	}
	if deps.prepareRelay == nil {
		deps.prepareRelay = defaults.prepareRelay
	}
	if deps.newObserver == nil {
		deps.newObserver = defaults.newObserver
	}
	if deps.newUsageService == nil {
		deps.newUsageService = defaults.newUsageService
	}
}

// ReconcileAgent converges the independent agent registration to its durable
// desired state. It does not require a live IPC endpoint.
func (desktop *DesktopUsage) ReconcileAgent(ctx context.Context) error {
	if desktop == nil || desktop.reconcileAgent == nil || ctx == nil {
		return fmt.Errorf("desktop usage agent reconciliation is not configured")
	}
	return desktop.reconcileAgent(ctx)
}

// BindUsageService starts the bridge event pump using the Wails event manager.
// It is intentionally separate because the emitter exists only after app.New.
func (desktop *DesktopUsage) BindUsageService(parent context.Context, emitter bridge.Emitter) (*bridge.UsageService, error) {
	if desktop == nil {
		return nil, fmt.Errorf("desktop usage is not configured")
	}
	if parent == nil {
		parent = context.Background()
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	if desktop.shuttingDown {
		return nil, fmt.Errorf("desktop usage is shutting down")
	}
	if desktop.usageService != nil {
		return desktop.usageService, nil
	}
	// 进程内运行时在这里启动：parent 是桌面级 ctx,不会像 reconcile 那样被超时取消。
	// Start 立即返回,重活在后台跑,首次 RPC 才等待就绪。
	desktop.usageRuntime.Start(parent)
	eventsContext, cancel := context.WithCancel(parent)
	share := desktop.newShare(eventsContext)
	service, err := desktop.newUsageService(bridge.UsageServiceConfig{
		Client: desktop.healthClient(), AgentControl: desktop.cleanup,
		Emitter: emitter, Context: eventsContext, Share: share,
	})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create desktop usage bridge: %w", err)
	}
	desktop.usageService, desktop.eventsCancel, desktop.share = service, cancel, share
	return service, nil
}

// Start launches the Relay queue worker. Callers must invoke it before
// starting the proxy so accepted observations always have a consumer.
func (desktop *DesktopUsage) Start(ctx context.Context) error {
	if desktop == nil || desktop.relayHook == nil || ctx == nil {
		return fmt.Errorf("desktop usage start is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	if desktop.shuttingDown {
		return fmt.Errorf("desktop usage is shutting down")
	}
	if desktop.relayStarted {
		return nil
	}
	if err := desktop.relayHook.Start(ctx); err != nil {
		// Hook.Start owns cleanup of resources opened before it returns. Calling
		// terminal Shutdown here would close the one-shot Relay queue and make a
		// later retry silently discard every observation.
		return err
	}
	desktop.relayStarted = true
	return nil
}

// Shutdown must be called after the proxy stops producing observations. It
// stops desktop Relay capture before cancelling the bridge event pump.
func (desktop *DesktopUsage) Shutdown(ctx context.Context) error {
	if desktop == nil || ctx == nil {
		return fmt.Errorf("desktop usage shutdown is not configured")
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	desktop.shuttingDown = true
	if desktop.share != nil {
		desktop.share.Stop() // 最多等两秒多,cloudflared 不肯退就强制结束
	}
	var err error
	if desktop.relayStarted {
		err = desktop.relayHook.Shutdown(ctx)
		if err == nil {
			desktop.relayStarted = false
		}
	}
	if desktop.eventsCancel != nil {
		desktop.eventsCancel()
		desktop.eventsCancel = nil
	}
	if desktop.usageRuntime != nil {
		err = errors.Join(err, desktop.usageRuntime.Shutdown(ctx))
	}
	return err
}

func (desktop *DesktopUsage) ProxyOption() bridge.ProxyServiceOption {
	if desktop == nil {
		return nil
	}
	return desktop.proxyOption
}

func (desktop *DesktopUsage) UsageService() *bridge.UsageService {
	if desktop == nil {
		return nil
	}
	desktop.mu.Lock()
	defer desktop.mu.Unlock()
	return desktop.usageService
}

func (desktop *DesktopUsage) Cleanup() *agent.Cleanup {
	if desktop == nil {
		return nil
	}
	return desktop.cleanup
}

func (desktop *DesktopUsage) UpdaterLifecycle() updater.UsageUpdateLifecycle {
	if desktop == nil || desktop.cleanup == nil {
		return nil
	}
	return desktop.cleanup
}

func (desktop *DesktopUsage) RelayHook() agent.LifecycleHook {
	if desktop == nil {
		return nil
	}
	return desktop.relayHook
}
