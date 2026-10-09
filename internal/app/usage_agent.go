package app

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/appdata"
	"cursor/internal/logger"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/quicktally"
	"cursor/internal/usage/realtime"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/service"
	"cursor/internal/usage/store"
	"os"
)

type (
	usageAgentProcess      interface{ Run(context.Context) error }
	usageAgentDependencies struct {
		desired        func(context.Context) (bool, error)
		prepare        func() error
		openStore      func(context.Context, string) (*store.Store, error)
		openCatalog    func() (*usageruntime.ExporterSnapshotCatalog, error)
		newBlobStore   func() store.BlobStore
		newOTelFactory func(usageAgentOTelFactoryInput) (usageruntime.OTelRuntimeFactory, error)
		newRunner      func(agent.RunnerConfig) (usageAgentProcess, error)
	}
	usageAgentOTelFactoryInput struct {
		Ingest         realtime.IngestClient
		Evidence       realtime.EvidenceStore
		Cursors        otel.RawBodyCursorStore
		Diagnostics    otel.FanoutDiagnosticSink
		Outbox         *usageruntime.OutboxRegistry
		Overlay        *usageruntime.OverlayControl
		Health         *usageruntime.RuntimeHealth
		SourceTokens   map[overlay.Source]string
		RawBodyGap     otel.RawBodyGapCallback
		Catalog        *usageruntime.ExporterSnapshotCatalog
		FanoutAppender *usageruntime.CurrentFanoutAppender
	}
)

func RunUsageAgent(ctx context.Context) error {
	return runUsageAgent(ctx, productionUsageAgentDependencies())
}
func runUsageAgent(ctx context.Context, dependencies usageAgentDependencies) error {
	if ctx == nil {
		return errors.New("usage agent context is required")
	}
	if dependencies.desired == nil {
		return errors.New("usage agent desired-state dependency is required")
	}
	desired, err := dependencies.desired(ctx)
	if err != nil {
		return fmt.Errorf("read usage agent desired state: %w", err)
	}
	if !desired {
		return nil
	}
	process, err := buildUsageAgent(ctx, dependencies)
	if err != nil {
		return err
	}
	return process.Run(ctx)
}
func productionUsageAgentDependencies() usageAgentDependencies {
	intent := agent.NewIntentStore()
	return usageAgentDependencies{
		desired: intent.Desired,
		prepare: appdata.EnsureAssistantHome,
		openStore: func(ctx context.Context, path string) (*store.Store, error) {
			return store.Open(ctx, path)
		},
		openCatalog:    usageruntime.OpenExporterSnapshotCatalog,
		newBlobStore:   store.NewBlobStore,
		newOTelFactory: newProductionUsageAgentOTelFactory,
		newRunner: func(config agent.RunnerConfig) (usageAgentProcess, error) {
			return agent.NewRunner(config)
		},
	}
}
func buildUsageAgent(ctx context.Context, dependencies usageAgentDependencies) (usageAgentProcess, error) {
	config, owner, err := buildUsageRuntimeConfig(ctx, dependencies)
	if err != nil {
		return nil, err
	}
	process, err := dependencies.newRunner(config)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create usage runner: %w", err), owner.closeIfNeeded())
	}
	return &usageAgentOwnedProcess{process: process, resource: owner}, nil
}

// buildUsageRuntimeConfig opens storage and composes the usage runtime. Both the
// legacy background agent and the in-process desktop runtime consume it, so the
// collectors, scheduler and service graph stay identical across the two hosts.
func buildUsageRuntimeConfig(ctx context.Context,
	dependencies usageAgentDependencies,
) (agent.RunnerConfig, *usageAgentResourceHook, error) {
	if err := validateUsageAgentDependencies(dependencies); err != nil {
		return agent.RunnerConfig{}, nil, err
	}
	if err := dependencies.prepare(); err != nil {
		return agent.RunnerConfig{}, nil, fmt.Errorf("prepare usage agent: %w", err)
	}
	database, err := dependencies.openStore(ctx, appdata.UsageDatabasePath())
	if err != nil {
		return agent.RunnerConfig{}, nil, fmt.Errorf("open usage database: %w", err)
	}
	catalog, err := dependencies.openCatalog()
	if err != nil {
		return agent.RunnerConfig{}, nil,
			errors.Join(fmt.Errorf("open usage exporter snapshot catalog: %w", err), database.Close())
	}
	owner := newUsageAgentResourceHook(database.CancelBackgroundWork,
		func() error { return errors.Join(catalog.Close(), database.Close()) })
	config, err := composeUsageAgent(usageAgentCompositionInput{ctx: ctx, database: database,
		blobs: dependencies.newBlobStore(), catalog: catalog, owner: owner, dependencies: dependencies})
	if err != nil {
		return agent.RunnerConfig{}, nil, errors.Join(err, owner.closeIfNeeded())
	}
	return config, owner, nil
}
func validateUsageAgentDependencies(dependencies usageAgentDependencies) error {
	if dependencies.desired == nil || dependencies.prepare == nil || dependencies.openStore == nil ||
		dependencies.openCatalog == nil || dependencies.newBlobStore == nil ||
		dependencies.newOTelFactory == nil || dependencies.newRunner == nil {
		return errors.New("usage agent build dependencies are required")
	}
	return nil
}

func composeUsageAgent(input usageAgentCompositionInput) (agent.RunnerConfig, error) {
	adapters, err := buildUsageAgentAdapters(input.database, input.blobs)
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	sourceTokens, appender, err := wireUsageOutbox(&adapters, input.catalog)
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	settings, scheduler, scans, err := buildUsageCollection(usageCollectionInput{ctx: input.ctx,
		database: input.database, blobs: input.blobs, pricing: adapters.pricing, ingest: adapters.ingest})
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	serviceInstance, hooks, err := buildUsageAgentService(usageAgentServiceInput{database: input.database,
		adapters: adapters, settings: settings, scans: scans, dependencies: input.dependencies,
		sourceTokens: sourceTokens, catalog: input.catalog, fanoutAppender: appender})
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	paths, err := agent.DefaultIPCPaths()
	if err != nil {
		return agent.RunnerConfig{}, fmt.Errorf("resolve usage IPC paths: %w", err)
	}
	hooks = append([]agent.LifecycleHook{input.owner}, hooks...)
	hooks = append(hooks, &repriceHook{pricing: adapters.pricing, store: input.database},
		&bucketWarmHook{store: input.database})
	return agent.RunnerConfig{Paths: paths, Service: serviceInstance, Events: adapters.events,
		Scheduler: scheduler, Hooks: hooks}, nil
}

// repriceHook 在 agent 启动后后台补价:历史上未定价的 attempts、按社区价算过的 attempts,以及冻结时引用的
// 精选条目已被当前精选表修正的已定价 attempts。摄入冻结价策略让引擎和目录升级只作用于
// 新数据,存量行靠这条启动自愈路径追平;没有可补的行时只花一次分页只读扫描。
type repriceHook struct {
	pricing *usageruntime.Pricing
	store   *store.Store
	cancel  context.CancelFunc
}

func (hook *repriceHook) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	hook.cancel = cancel
	go func() {
		count, err := hook.pricing.RepriceStored(ctx, hook.store,
			usageruntime.RepriceScope{Corrections: true, Community: true})
		if err != nil && ctx.Err() == nil {
			logger.Errorf("历史用量补价失败: %v", err)
			return
		}
		if count > 0 {
			logger.Infof("历史用量补价完成 repriced=%d", count)
		}
	}()
	return nil
}

func (hook *repriceHook) Shutdown(context.Context) error {
	if hook.cancel != nil {
		hook.cancel()
	}
	return nil
}

func buildUsageCollection(input usageCollectionInput) (*usageruntime.SettingsAdapter, *agent.Scheduler, *usageruntime.ScanController, error) {
	observer := &usageScheduleObserver{}
	settings, err := usageruntime.NewSettingsStore(input.database, input.pricing, observer)
	if err != nil {
		return nil, nil, nil, err
	}
	rebuilder, err := usageruntime.NewIndexRebuilder(usageruntime.IndexRebuilderConfig{
		Artifacts: input.database, Blobs: input.blobs, Search: input.database,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	sources := newUsageCollectors(input.database)
	scanner, err := usageruntime.NewScanner(usageruntime.ScannerConfig{Settings: settings,
		Coordinator: usageruntime.CollectorCoordinator{Store: input.ingest,
			BackfillSpaceGuard: usageruntime.NewProductionBackfillSpaceGuard()},
		Collectors: sources, IndexRebuilder: rebuilder,
		// 快速通道:轻解析先出数,完整管线逐文件顶替(查询侧按 checkpoint 排除)。
		QuickTally: input.database, QuickCollect: func(ctx context.Context, exclude map[string]struct{}, sources map[string]bool) []usage.QuickTallyRow {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil
			}
			return quicktally.Collect(ctx, home, exclude, sources)
		}})
	if err != nil {
		return nil, nil, nil, err
	}
	scheduler, err := agent.NewScheduler(agent.SchedulerConfig{Scanner: scanner})
	if err != nil {
		return nil, nil, nil, err
	}
	schedule, err := usageruntime.NewScheduleAdapter(scheduler)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := observer.bind(schedule); err != nil {
		return nil, nil, nil, err
	}
	if err := initializeUsageSettings(input.ctx, settings, observer); err != nil {
		return nil, nil, nil, err
	}
	scans, err := usageruntime.NewScanController(scheduler)
	return settings, scheduler, scans, err
}

func initializeUsageSettings(ctx context.Context, settings *usageruntime.SettingsAdapter,
	observer *usageScheduleObserver) error {
	snapshot, err := settings.Load(ctx)
	if err != nil {
		return fmt.Errorf("load usage settings: %w", err)
	}
	if !snapshot.Exists {
		return nil
	}
	if err := observer.ValidateCommittedSettings(snapshot.Settings); err != nil {
		return fmt.Errorf("validate usage schedule: %w", err)
	}
	observer.SettingsCommitted(snapshot.Settings)
	return nil
}

func buildUsageAgentService(input usageAgentServiceInput) (*service.Service, []agent.LifecycleHook, error) {
	overlayControl, err := usageruntime.NewProductionOverlayControl(input.sourceTokens)
	if err != nil {
		return nil, nil, fmt.Errorf("create usage overlay control: %w", err)
	}
	cleanup, err := agent.NewCleanup(overlayControl)
	if err != nil {
		return nil, nil, fmt.Errorf("create usage cleanup control: %w", err)
	}
	orphanMonitor := &agent.OrphanMonitor{Cleanup: cleanup}
	realtimeHook, err := usageruntime.NewRealtimeHook(usageruntime.RealtimeHookConfig{
		Ingest: input.adapters.ingest, Evidence: input.adapters.evidence,
		DiagnosticGaps: input.adapters.ingest, Outbox: input.adapters.outbox, Health: input.adapters.health,
	})
	if err != nil {
		return nil, nil, err
	}
	factory, err := input.dependencies.newOTelFactory(usageAgentOTelFactoryInput{Ingest: input.adapters.ingest,
		Evidence: input.adapters.evidence, Cursors: input.adapters.rawCursors,
		Diagnostics: input.adapters.diagnostics, Outbox: input.adapters.outbox, Overlay: overlayControl,
		Health: input.adapters.health, SourceTokens: input.sourceTokens,
		RawBodyGap: input.adapters.runtimeGaps.RawBodyCallback(), Catalog: input.catalog,
		FanoutAppender: input.fanoutAppender})
	if err != nil {
		return nil, nil, fmt.Errorf("create usage OTel factory: %w", err)
	}
	otelControl, err := usageruntime.NewOTelController(usageruntime.OTelControllerConfig{
		Settings: input.settings, Factory: factory, AllowDegradedStart: true,
		OnStartupFailure: func(code string, cause error) {
			logger.Errorf("%s: %v", desktopUsageOTelDegradedMessage, cause)
			input.adapters.health.RecordOTelStartupFailure(code)
		},
		OnStartupRecovery: input.adapters.health.ClearOTelStartupFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	instance, err := service.New(service.Config{Repository: input.adapters.repository,
		ArtifactReader: input.adapters.artifacts, SettingsStore: input.settings, ScanController: input.scans,
		PricingUpdater: input.adapters.pricing, AgentControl: usageAgentSelfControl{}, OTelControl: otelControl,
		OnError: func(operation string, cause error) {
			logger.Errorf("用量服务 %s 失败: %v", operation, cause)
		}})
	return instance, []agent.LifecycleHook{input.adapters.indexing, orphanMonitor, realtimeHook, otelControl}, err
}

// bucketWarmHook 启动后后台预建桶缓存。首次构建是 O(全库)(真机 30~40 秒),
// 留给用户点开用量页时做,就是先看一次 15 秒超时错误;提前预热掉,点进去直接命中。
type bucketWarmHook struct {
	store  *store.Store
	cancel context.CancelFunc
	done   chan struct{}
}

func (hook *bucketWarmHook) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	hook.cancel, hook.done = cancel, make(chan struct{})
	go func() {
		defer close(hook.done)
		zone := systemIANATimezone()
		if zone == "" {
			return
		}
		// 关停一开始 store 的后台工作就被叫停(早于本 hook 的 Shutdown),这时返回的
		// 取消是正常退出,不记成故障。
		if err := hook.store.WarmBucketCache(ctx, zone); err != nil && ctx.Err() == nil &&
			!errors.Is(err, context.Canceled) {
			logger.Errorf("用量桶缓存预热失败 timezone=%s: %v", zone, err)
		}
	}()
	return nil
}

// Shutdown 叫停预热并等它退出(受关停预算约束),owner 关库时就不再有构建在跑。
func (hook *bucketWarmHook) Shutdown(ctx context.Context) error {
	if hook.cancel != nil {
		hook.cancel()
	}
	if hook.done != nil {
		select {
		case <-hook.done:
		case <-ctx.Done():
		}
	}
	return nil
}
