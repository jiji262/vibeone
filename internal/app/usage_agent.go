package app

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/appdata"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/collector/claude"
	"cursor/internal/usage/collector/codex"
	"cursor/internal/usage/collector/legacy"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/realtime"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

type (
	usageAgentProcess      interface{ Run(context.Context) error }
	usageAgentDependencies struct {
		desired        func(context.Context) (bool, error)
		prepare        func() error
		openStore      func(context.Context, string) (*store.Store, error)
		newBlobStore   func() store.BlobStore
		newOTelFactory func(usageAgentOTelFactoryInput) (usageruntime.OTelRuntimeFactory, error)
		newRunner      func(agent.RunnerConfig) (usageAgentProcess, error)
	}
	usageAgentOTelFactoryInput struct {
		Ingest       realtime.IngestClient
		Evidence     realtime.EvidenceStore
		Cursors      otel.RawBodyCursorStore
		Diagnostics  otel.FanoutDiagnosticSink
		Outbox       *usageruntime.OutboxRegistry
		Overlay      *usageruntime.OverlayControl
		Health       *usageruntime.RuntimeHealth
		SourceTokens map[overlay.Source]string
		RawBodyGap   otel.RawBodyGapCallback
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
		newBlobStore:   store.NewBlobStore,
		newOTelFactory: newProductionUsageAgentOTelFactory,
		newRunner: func(config agent.RunnerConfig) (usageAgentProcess, error) {
			return agent.NewRunner(config)
		},
	}
}
func buildUsageAgent(ctx context.Context, dependencies usageAgentDependencies) (usageAgentProcess, error) {
	if err := validateUsageAgentDependencies(dependencies); err != nil {
		return nil, err
	}
	if err := dependencies.prepare(); err != nil {
		return nil, fmt.Errorf("prepare usage agent: %w", err)
	}
	database, err := dependencies.openStore(ctx, appdata.UsageDatabasePath())
	if err != nil {
		return nil, fmt.Errorf("open usage database: %w", err)
	}
	owner := newUsageAgentResourceHook(database.Close)
	config, err := composeUsageAgent(usageAgentCompositionInput{ctx: ctx, database: database,
		blobs: dependencies.newBlobStore(), owner: owner, dependencies: dependencies})
	if err != nil {
		return nil, errors.Join(err, owner.closeIfNeeded())
	}
	process, err := dependencies.newRunner(config)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create usage runner: %w", err), owner.closeIfNeeded())
	}
	return &usageAgentOwnedProcess{process: process, resource: owner}, nil
}
func validateUsageAgentDependencies(dependencies usageAgentDependencies) error {
	if dependencies.desired == nil || dependencies.prepare == nil || dependencies.openStore == nil || dependencies.newBlobStore == nil ||
		dependencies.newOTelFactory == nil || dependencies.newRunner == nil {
		return errors.New("usage agent build dependencies are required")
	}
	return nil
}

type usageAgentAdapters struct {
	repository  *usageruntime.HealthDecoratedRepository
	artifacts   *usageruntime.ArtifactReader
	events      *usageruntime.EventRepository
	evidence    *usageruntime.EvidenceStore
	rawCursors  *usageruntime.RawBodyCursorAdapter
	diagnostics *usageruntime.PersistentFanoutDiagnosticSink
	outbox      *usageruntime.OutboxRegistry
	pricing     *usageruntime.Pricing
	ingest      *usageruntime.PricedIngest
	health      *usageruntime.RuntimeHealth
	runtimeGaps *usageruntime.RuntimeGapSink
}

func composeUsageAgent(input usageAgentCompositionInput) (agent.RunnerConfig, error) {
	adapters, err := buildUsageAgentAdapters(input.database, input.blobs)
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	settings, scheduler, scans, err := buildUsageCollection(usageCollectionInput{ctx: input.ctx,
		database: input.database, blobs: input.blobs, pricing: adapters.pricing, ingest: adapters.ingest})
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	serviceInstance, hooks, err := buildUsageAgentService(usageAgentServiceInput{database: input.database,
		adapters: adapters, settings: settings, scans: scans, dependencies: input.dependencies})
	if err != nil {
		return agent.RunnerConfig{}, err
	}
	paths, err := agent.DefaultIPCPaths()
	if err != nil {
		return agent.RunnerConfig{}, fmt.Errorf("resolve usage IPC paths: %w", err)
	}
	hooks = append([]agent.LifecycleHook{input.owner}, hooks...)
	return agent.RunnerConfig{Paths: paths, Service: serviceInstance, Events: adapters.events,
		Scheduler: scheduler, Hooks: hooks}, nil
}

func buildUsageAgentAdapters(database *store.Store, blobs store.BlobStore) (usageAgentAdapters, error) {
	updater, err := pricing.NewUpdater(pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath()})
	if err != nil {
		return usageAgentAdapters{}, fmt.Errorf("create usage pricing updater: %w", err)
	}
	pricingAdapter, err := usageruntime.NewPricing(updater)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	pricedIngest, err := usageruntime.NewPricedIngest(database, pricingAdapter)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	repository, err := usageruntime.NewRepository(database, pricingAdapter)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	health := usageruntime.NewRuntimeHealth()
	runtimeGaps, err := usageruntime.NewRuntimeGapSink(pricedIngest, health)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	healthRepository, err := usageruntime.NewHealthDecoratedRepository(repository, health)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	artifacts, err := usageruntime.NewArtifactReader(database, blobs)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	events, err := usageruntime.NewEventRepository(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	evidence, err := usageruntime.NewEvidenceStore(blobs)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	rawCursors, err := usageruntime.NewRawBodyCursorStore(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	diagnostics, err := usageruntime.NewPersistentFanoutDiagnosticSink(database)
	if err != nil {
		return usageAgentAdapters{}, err
	}
	outbox := usageruntime.NewOutboxRegistry(usageruntime.OutboxRegistryConfig{Diagnostics: diagnostics, Health: health})
	return usageAgentAdapters{repository: healthRepository,
		artifacts: artifacts, events: events, evidence: evidence, rawCursors: rawCursors,
		diagnostics: diagnostics, outbox: outbox, pricing: pricingAdapter, ingest: pricedIngest,
		health: health, runtimeGaps: runtimeGaps}, nil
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
	sources := []collector.Collector{claude.New(claude.Options{}), codex.New(), legacy.New(appdata.UsageFilePath())}
	scanner, err := usageruntime.NewScanner(usageruntime.ScannerConfig{Settings: settings,
		Coordinator: usageruntime.CollectorCoordinator{Store: input.ingest,
			BackfillSpaceGuard: usageruntime.NewProductionBackfillSpaceGuard()},
		Collectors: sources, IndexRebuilder: rebuilder})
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
	sourceTokens, err := loadUsageAgentSourceTokens()
	if err != nil {
		return nil, nil, err
	}
	overlayControl, err := usageruntime.NewProductionOverlayControl(sourceTokens)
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
		Health: input.adapters.health, SourceTokens: sourceTokens, RawBodyGap: input.adapters.runtimeGaps.RawBodyCallback()})
	if err != nil {
		return nil, nil, fmt.Errorf("create usage OTel factory: %w", err)
	}
	otelControl, err := usageruntime.NewOTelController(usageruntime.OTelControllerConfig{
		Settings: input.settings, Factory: factory, AllowDegradedStart: true,
		OnStartupFailure:  input.adapters.health.RecordOTelStartupFailure,
		OnStartupRecovery: input.adapters.health.ClearOTelStartupFailure,
	})
	if err != nil {
		return nil, nil, err
	}
	instance, err := service.New(service.Config{Repository: input.adapters.repository,
		ArtifactReader: input.adapters.artifacts, SettingsStore: input.settings, ScanController: input.scans,
		PricingUpdater: input.adapters.pricing, AgentControl: usageAgentSelfControl{}, OTelControl: otelControl})
	return instance, []agent.LifecycleHook{orphanMonitor, realtimeHook, otelControl}, err
}
