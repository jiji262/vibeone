package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"cursor/internal/appdata"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	"cursor/internal/usage/runtime"
)

const usageAgentOTelProducer = "vibeone-otel"

type productionUsageAgentOTelFactory struct {
	input       usageAgentOTelFactoryInput
	loader      *runtime.OriginalExporterSnapshotLoader
	listen      func() (net.Listener, error)
	newReceiver func(otel.Config, realtime.DurableSink) (*otel.Receiver, error)
}

type usageAgentOTelGeneration struct {
	sourceTokens map[overlay.Source]string
	sequencer    *realtime.ProducerSequencer
	snapshot     otel.OriginalExporterSnapshot
	snapshotID   otel.ExporterSnapshotID
	capture      *realtime.CaptureSpool
	fanout       *realtime.FanoutSpool
}

func newProductionUsageAgentOTelFactory(input usageAgentOTelFactoryInput) (runtime.OTelRuntimeFactory, error) {
	if input.Ingest == nil || input.Evidence == nil || input.Cursors == nil || input.Diagnostics == nil ||
		input.Outbox == nil || input.Overlay == nil || input.Health == nil || input.RawBodyGap == nil ||
		input.Catalog == nil || input.FanoutAppender == nil || len(input.SourceTokens) != 2 ||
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

// usageAgentPlannerLocalTokens 汇总转发前必须剥掉的本机凭据。
func usageAgentPlannerLocalTokens(generation usageAgentOTelGeneration) []string {
	return []string{generation.sourceTokens[overlay.Claude], generation.sourceTokens[overlay.Codex]}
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
	snapshotID, err := factory.input.Catalog.Create(ctx, snapshot)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	return factory.buildGeneration(usageAgentOTelGeneration{sourceTokens: factory.input.SourceTokens,
		sequencer: sequencer, snapshot: snapshot, snapshotID: snapshotID})
}

func (factory *productionUsageAgentOTelFactory) buildGeneration(
	generation usageAgentOTelGeneration,
) (runtime.OTelRuntimeChildren, error) {
	capture, err := realtime.OpenCaptureSpool()
	if err != nil {
		return runtime.OTelRuntimeChildren{}, err
	}
	fanoutSpool, err := realtime.OpenFanoutSpool()
	if err != nil {
		return runtime.OTelRuntimeChildren{}, errors.Join(err, capture.Close())
	}
	generation.capture, generation.fanout = capture, fanoutSpool
	children, err := factory.buildChildren(generation)
	if err != nil {
		return runtime.OTelRuntimeChildren{}, errors.Join(err, fanoutSpool.Close(), capture.Close())
	}
	return children, nil
}

func (factory *productionUsageAgentOTelFactory) buildChildren(generation usageAgentOTelGeneration) (runtime.OTelRuntimeChildren, error) {
	planner := otel.NewFanoutPlanner(generation.snapshot, generation.fanout, otel.FanoutPlannerOptions{
		SnapshotID:     generation.snapshotID,
		LocalTokens:    usageAgentPlannerLocalTokens(generation),
		LocalEndpoints: []string{otel.DefaultAddress},
	})
	receiver, err := factory.newReceiver(otel.Config{SourceTokens: generation.sourceTokens,
		Sequencer: generation.sequencer, Fanout: planner,
		Diagnostics: factory.input.Diagnostics}, generation.capture)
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
	ownedFanout := &usageAgentOTelFanoutHook{hook: fanoutHook, registration: registration,
		resources: resources, appender: factory.input.FanoutAppender, fanout: generation.fanout}
	return runtime.OTelRuntimeChildren{Registration: ownedFanout, Receiver: receiverHook}, nil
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
	appender     *runtime.CurrentFanoutAppender
	fanout       *realtime.FanoutSpool
}

func (hook *usageAgentOTelFanoutHook) Start(ctx context.Context) error {
	if err := hook.hook.Start(ctx); err != nil {
		return errors.Join(err, hook.registration.Close(ctx), hook.resources.close())
	}
	if err := hook.appender.Bind(hook.fanout); err != nil {
		return errors.Join(err, hook.registration.Close(ctx), hook.hook.Shutdown(ctx), hook.resources.close())
	}
	return nil
}

func (hook *usageAgentOTelFanoutHook) Shutdown(ctx context.Context) error {
	if err := hook.registration.Close(ctx); err != nil {
		return err
	}
	if err := hook.appender.Unbind(ctx); err != nil {
		return err
	}
	return errors.Join(hook.hook.Shutdown(ctx), hook.resources.close())
}
