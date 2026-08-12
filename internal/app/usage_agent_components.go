package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	"cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

var errUsageAgentSelfDisable = errors.New("usage agent cannot disable its own process")

const usageAgentOTelProducer = "cursorhub-otel"

type productionUsageAgentOTelFactory struct {
	input       usageAgentOTelFactoryInput
	loader      *runtime.OriginalExporterSnapshotLoader
	listen      func() (net.Listener, error)
	newReceiver func(otel.Config, realtime.DurableSink) (*otel.Receiver, error)
}
type usageAgentCompositionInput struct {
	ctx          context.Context
	database     *store.Store
	blobs        store.BlobStore
	owner        *usageAgentResourceHook
	dependencies usageAgentDependencies
}
type usageCollectionInput struct {
	ctx      context.Context
	database *store.Store
	blobs    store.BlobStore
	pricing  *runtime.Pricing
	ingest   collector.IngestStore
}
type usageAgentServiceInput struct {
	database     *store.Store
	adapters     usageAgentAdapters
	settings     *runtime.SettingsAdapter
	scans        *runtime.ScanController
	dependencies usageAgentDependencies
}
type usageAgentOTelGeneration struct {
	sourceTokens map[overlay.Source]string
	sequencer    *realtime.ProducerSequencer
	snapshot     otel.OriginalExporterSnapshot
	capture      *realtime.CaptureSpool
	fanout       *realtime.FanoutSpool
}

func newProductionUsageAgentOTelFactory(input usageAgentOTelFactoryInput) (runtime.OTelRuntimeFactory, error) {
	if input.Ingest == nil || input.Evidence == nil || input.Cursors == nil || input.Diagnostics == nil ||
		input.Outbox == nil || input.Overlay == nil || input.Health == nil || input.RawBodyGap == nil || len(input.SourceTokens) != 2 ||
		input.SourceTokens[overlay.Claude] == "" || input.SourceTokens[overlay.Codex] == "" || input.SourceTokens[overlay.Claude] == input.SourceTokens[overlay.Codex] {
		return nil, errors.New("usage agent OTel factory dependencies are required")
	}
	loader, err := runtime.NewOriginalExporterSnapshotLoader(input.Overlay.Manager())
	if err != nil {
		return nil, err
	}
	input.SourceTokens = cloneUsageAgentSourceTokens(input.SourceTokens)
	return &productionUsageAgentOTelFactory{input: input, loader: loader, newReceiver: otel.NewReceiver}, nil
}

func loadUsageAgentSourceTokens() (map[overlay.Source]string, error) {
	master, err := otel.LoadOrCreateLocalToken()
	if err != nil {
		return nil, err
	}
	return otel.DeriveSourceTokens(master)
}

func cloneUsageAgentSourceTokens(tokens map[overlay.Source]string) map[overlay.Source]string {
	return map[overlay.Source]string{overlay.Claude: tokens[overlay.Claude], overlay.Codex: tokens[overlay.Codex]}
}

func (factory *productionUsageAgentOTelFactory) NewRuntime(ctx context.Context) (runtime.OTelRuntimeChildren, error) {
	if factory == nil || factory.loader == nil {
		return runtime.OTelRuntimeChildren{}, errors.New("usage agent OTel factory is not configured")
	}
	snapshot, err := factory.loader.LoadAll(ctx)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, fmt.Errorf("snapshot original usage exporters: %w", err)
	}
	sequencer, err := realtime.OpenProducerSequencer(usageAgentOTelProducer)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	return factory.buildGeneration(factory.input.SourceTokens, sequencer, snapshot)
}

func (factory *productionUsageAgentOTelFactory) buildGeneration(sourceTokens map[overlay.Source]string, sequencer *realtime.ProducerSequencer,
	snapshot otel.OriginalExporterSnapshot) (runtime.OTelRuntimeChildren, error) {
	capture, err := realtime.OpenCaptureSpool()
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	fanoutSpool, err := realtime.OpenFanoutSpool()
	if err != nil {
		return runtime.OTelRuntimeChildren{}, errors.Join(err, capture.Close())
	}
	generation := usageAgentOTelGeneration{sourceTokens: sourceTokens, sequencer: sequencer, snapshot: snapshot,
		capture: capture, fanout: fanoutSpool}
	children, err := factory.buildChildren(generation)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, errors.Join(err, fanoutSpool.Close(), capture.Close())
	}
	return children, nil
}

func (factory *productionUsageAgentOTelFactory) buildChildren(generation usageAgentOTelGeneration) (runtime.OTelRuntimeChildren, error) {
	planner := otel.NewFanoutPlanner(generation.snapshot, generation.fanout, otel.FanoutPlannerOptions{
		LocalTokens:    []string{generation.sourceTokens[overlay.Claude], generation.sourceTokens[overlay.Codex]},
		LocalEndpoints: []string{otel.DefaultAddress},
	})
	receiver, err := factory.newReceiver(otel.Config{SourceTokens: generation.sourceTokens, Sequencer: generation.sequencer,
		Fanout: planner, Diagnostics: factory.input.Diagnostics}, generation.capture)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	rawBody, err := otel.NewRawBodyWatcher(otel.RawBodyWatcherConfig{Root: appdata.UsageRawRootPath(),
		Sink: generation.capture, Cursors: factory.input.Cursors, Sequencer: generation.sequencer,
		OnGap: factory.input.RawBodyGap})
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	receiverHook, err := runtime.NewOTelHook(runtime.OTelHookConfig{Receiver: receiver,
		Listen: factory.listen, Overlay: factory.input.Overlay, RawBody: rawBody, Health: factory.input.Health})
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	fanout := otel.NewFanout(otel.FanoutOptions{LocalEndpoints: []string{otel.DefaultAddress}, Health: factory.input.Health})
	fanoutHook, err := runtime.NewFanoutHook(runtime.FanoutHookConfig{
		OpenSpool: func() (runtime.RuntimeFanoutSpool, error) { return generation.fanout, nil },
		Run:       fanout.Run, Drain: fanout.Drain, Health: factory.input.Health,
	})
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	registration, err := factory.input.Outbox.Register(planner)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	resources := &usageAgentOTelResources{capture: generation.capture}
	ownedFanout := &usageAgentOTelFanoutHook{hook: fanoutHook, registration: registration, resources: resources}
	return runtime.OTelRuntimeChildren{Receiver: receiverHook, Fanout: ownedFanout}, nil
}

type usageAgentOTelResources struct {
	capture         *realtime.CaptureSpool
	mu              sync.Mutex
	resourcesClosed bool
}

func (resources *usageAgentOTelResources) close() error {
	resources.mu.Lock()
	defer resources.mu.Unlock()
	if resources.resourcesClosed {
		return nil
	}
	resources.resourcesClosed = true
	return resources.capture.Close()
}

func (resources *usageAgentOTelResources) isClosed() bool {
	resources.mu.Lock()
	defer resources.mu.Unlock()
	return resources.resourcesClosed
}

type usageAgentOTelFanoutHook struct {
	hook         agent.LifecycleHook
	registration *runtime.OutboxRegistration
	resources    *usageAgentOTelResources
}

func (hook *usageAgentOTelFanoutHook) Start(ctx context.Context) error { return hook.hook.Start(ctx) }

func (hook *usageAgentOTelFanoutHook) Shutdown(ctx context.Context) error {
	if err := hook.registration.Close(ctx); err != nil {
		return err
	}
	return errors.Join(hook.hook.Shutdown(ctx), hook.resources.close())
}

type usageAgentSelfControl struct{}

func (usageAgentSelfControl) SetEnabled(_ context.Context, enabled bool) error {
	if enabled {
		return nil
	}
	return errUsageAgentSelfDisable
}

type usageAgentOwnedProcess struct {
	process  usageAgentProcess
	resource *usageAgentResourceHook
}

func (process *usageAgentOwnedProcess) Run(ctx context.Context) error {
	if process == nil || process.process == nil || process.resource == nil {
		return errors.New("usage agent process is not configured")
	}
	runErr := process.process.Run(ctx)
	return errors.Join(runErr, process.resource.closeIfNeeded())
}

type usageAgentResourceHook struct {
	mu        sync.Mutex
	close     func() error
	attempted bool
	result    error
}

func newUsageAgentResourceHook(close func() error) *usageAgentResourceHook {
	return &usageAgentResourceHook{close: close}
}

func (*usageAgentResourceHook) Start(context.Context) error { return nil }

func (resource *usageAgentResourceHook) Shutdown(context.Context) error {
	return resource.closeResource()
}

func (resource *usageAgentResourceHook) closeIfNeeded() error {
	resource.mu.Lock()
	alreadyAttempted := resource.attempted
	resource.mu.Unlock()
	if alreadyAttempted {
		return nil
	}
	return resource.closeResource()
}

func (resource *usageAgentResourceHook) closeResource() error {
	resource.mu.Lock()
	defer resource.mu.Unlock()
	if resource.attempted {
		return resource.result
	}
	resource.attempted = true
	if resource.close == nil {
		resource.result = errors.New("usage agent resource closer is required")
	} else {
		resource.result = resource.close()
	}
	return resource.result
}

type usageScheduleObserver struct {
	mu       sync.RWMutex
	observer runtime.SettingsPostCommitObserver
}

func (observer *usageScheduleObserver) bind(target runtime.SettingsPostCommitObserver) error {
	if target == nil {
		return errors.New("usage schedule observer is required")
	}
	observer.mu.Lock()
	defer observer.mu.Unlock()
	if observer.observer != nil {
		return errors.New("usage schedule observer is already bound")
	}
	observer.observer = target
	return nil
}

func (observer *usageScheduleObserver) ValidateCommittedSettings(settings usage.Settings) error {
	target := observer.target()
	if target == nil {
		return errors.New("usage schedule observer is not bound")
	}
	return target.ValidateCommittedSettings(settings)
}

func (observer *usageScheduleObserver) SettingsCommitted(settings usage.Settings) {
	if target := observer.target(); target != nil {
		target.SettingsCommitted(settings)
	}
}

func (observer *usageScheduleObserver) target() runtime.SettingsPostCommitObserver {
	observer.mu.RLock()
	defer observer.mu.RUnlock()
	return observer.observer
}
