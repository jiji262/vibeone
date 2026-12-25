package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"cursor/internal/backend/relay"
	"cursor/internal/bridge"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	usageRuntime "cursor/internal/usage/runtime"
)

func TestNewDesktopUsageComposesOneSharedLifecycle(t *testing.T) {
	fixture := newDesktopCompositionFixture(t)
	openCalls := 0
	desktop, err := newDesktopUsage(DesktopUsageConfig{OpenSequencer: func(string) (usageRuntime.RelaySequencer, error) {
		openCalls++
		return &desktopSequencerStub{lease: fixture.lease}, nil
	}}, fixture.dependencies())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fixture.calls, []string{"overlay", "cleanup", "relay", "observer"}) {
		t.Fatalf("composition calls = %v", fixture.calls)
	}
	if openCalls != 1 || desktop.Cleanup() != fixture.cleanup || desktop.UpdaterLifecycle() != fixture.cleanup || desktop.RelayHook() != fixture.hook {
		t.Fatalf("desktop accessors are not the composed instances")
	}
	if desktop.ProxyOption() == nil || desktop.UsageService() != nil {
		t.Fatalf("desktop proxy/service accessors are incomplete")
	}
}

func TestDesktopUsageStartsHookAndCancelsEventsAfterHookShutdown(t *testing.T) {
	desktop, hook, captured := desktopUsageForLifecycleTest(t)
	service, err := desktop.BindUsageService(context.Background(), nil)
	if err != nil || service == nil || desktop.UsageService() != service {
		t.Fatalf("BindUsageService() = %#v, %v", service, err)
	}
	if err := desktop.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	hook.beforeShutdown = func() {
		if err := (*captured).Err(); err != nil {
			t.Fatalf("event context cancelled before relay shutdown: %v", err)
		}
	}
	if err := desktop.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hook.calls, []string{"start", "shutdown"}) {
		t.Fatalf("hook calls = %v", hook.calls)
	}
	if err := (*captured).Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("event context error = %v", err)
	}
}

func TestDesktopUsageShutdownFailureStillCancelsEventsAndCanRetry(t *testing.T) {
	desktop, hook, captured := desktopUsageForLifecycleTest(t)
	if _, err := desktop.BindUsageService(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if err := desktop.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("relay drain failed")
	hook.shutdownErr = sentinel
	if err := desktop.Shutdown(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if err := (*captured).Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("failed shutdown left event pump running: %v", err)
	}
	hook.shutdownErr = nil
	if err := desktop.Shutdown(context.Background()); err != nil {
		t.Fatalf("retry Shutdown() error = %v", err)
	}
	if !reflect.DeepEqual(hook.calls, []string{"start", "shutdown", "shutdown"}) {
		t.Fatalf("retry hook calls = %v", hook.calls)
	}
}

func TestDesktopUsageStartFailureCanRetryWithoutTerminalShutdown(t *testing.T) {
	desktop, hook, _ := desktopUsageForLifecycleTest(t)
	startErr := errors.New("start failed")
	hook.startErr = startErr
	if err := desktop.Start(context.Background()); !errors.Is(err, startErr) {
		t.Fatalf("Start() error = %v", err)
	}
	if !reflect.DeepEqual(hook.calls, []string{"start"}) {
		t.Fatalf("failed start calls = %v", hook.calls)
	}
	hook.startErr = nil
	if err := desktop.Start(context.Background()); err != nil {
		t.Fatalf("retry Start() error = %v", err)
	}
}

func TestBindUsageServiceFailureCancelsItsEventContext(t *testing.T) {
	desktop, _, captured := desktopUsageForLifecycleTest(t)
	sentinel := errors.New("bridge failed")
	desktop.newUsageService = func(config bridge.UsageServiceConfig) (*bridge.UsageService, error) {
		*captured = config.Context
		return nil, sentinel
	}
	if service, err := desktop.BindUsageService(context.Background(), nil); service != nil || !errors.Is(err, sentinel) {
		t.Fatalf("BindUsageService() = %#v, %v", service, err)
	}
	if err := (*captured).Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("failed bridge context error = %v", err)
	}
}

func TestBindUsageServiceAndAccessorAreConcurrentSafe(t *testing.T) {
	desktop, _, _ := desktopUsageForLifecycleTest(t)
	results := make(chan *bridge.UsageService, 8)
	for range cap(results) {
		go func() {
			service, err := desktop.BindUsageService(context.Background(), nil)
			if err != nil {
				t.Errorf("BindUsageService() error = %v", err)
			}
			results <- service
		}()
	}
	var first *bridge.UsageService
	for range cap(results) {
		service := <-results
		if first == nil {
			first = service
		}
		if service != first || desktop.UsageService() != first {
			t.Fatal("concurrent binding created more than one usage service")
		}
	}
}

func TestDesktopUsageCompositionSurvivesUnavailableIPC(t *testing.T) {
	deps := defaultDesktopUsageDependencies()
	// 生产实现会打开真实的 ~/.vibeone 用量数据库；测试必须替换掉。
	deps.startUsageRuntime = func(context.Context) (*agent.InProcess, error) {
		return nil, errors.New("usage runtime is disabled in tests")
	}
	deps.defaultIPCPaths = func() (agent.IPCPaths, error) { return missingDesktopIPCPaths(t), nil }
	deps.newOverlayControl = func() (agent.OverlayRestorer, bridge.UsageOverlayComposer, error) {
		control := &desktopOverlayStub{}
		return control, control, nil
	}
	deps.prepareRelay = desktopPreparedRelay
	desktop, err := newDesktopUsage(DesktopUsageConfig{OpenSequencer: desktopOpenSequencer}, deps)
	if err != nil {
		t.Fatal(err)
	}
	service, err := desktop.BindUsageService(context.Background(), nil)
	if err != nil || desktop.Cleanup() == nil {
		t.Fatalf("desktop composition service=%#v cleanup=%#v error=%v", service, desktop.Cleanup(), err)
	}
	health, err := service.GetUsageHealth()
	if err != nil || health.Agent.IPCConnected || health.Agent.Running {
		t.Fatalf("unavailable health = %#v, %v", health.Agent, err)
	}
}

type desktopCompositionFixture struct {
	t       *testing.T
	paths   agent.IPCPaths
	control *desktopOverlayStub
	cleanup *agent.Cleanup
	hook    *desktopHookStub
	queue   *realtime.RelayQueue
	lease   realtime.RelaySequenceLease
	calls   []string
}

func newDesktopCompositionFixture(t *testing.T) *desktopCompositionFixture {
	return &desktopCompositionFixture{
		t: t, paths: missingDesktopIPCPaths(t), control: &desktopOverlayStub{},
		cleanup: &agent.Cleanup{}, hook: &desktopHookStub{}, queue: realtime.NewRelayQueue(1),
		lease: realtime.RelaySequenceLease{ProducerID: "desktop", Start: 7, End: 17},
	}
}

func (fixture *desktopCompositionFixture) dependencies() desktopUsageDependencies {
	return desktopUsageDependencies{
		// 绝不能走生产实现：它会打开真实的 ~/.vibeone 用量数据库。
		startUsageRuntime: func(context.Context) (*agent.InProcess, error) {
			fixture.calls = append(fixture.calls, "runtime")
			return nil, errors.New("usage runtime is disabled in tests")
		},
		defaultIPCPaths: func() (agent.IPCPaths, error) {
			fixture.calls = append(fixture.calls, "paths")
			return fixture.paths, nil
		},
		newClient: func(config agent.ClientConfig) (*agent.Client, error) {
			fixture.calls = append(fixture.calls, "client")
			if config.Paths != fixture.paths {
				fixture.t.Fatalf("client paths = %#v", config.Paths)
			}
			return agent.NewClient(config)
		},
		newOverlayControl: func() (agent.OverlayRestorer, bridge.UsageOverlayComposer, error) {
			fixture.calls = append(fixture.calls, "overlay")
			return fixture.control, fixture.control, nil
		},
		newCleanup: func(got agent.OverlayRestorer) (*agent.Cleanup, error) {
			fixture.calls = append(fixture.calls, "cleanup")
			if got != fixture.control {
				fixture.t.Fatal("cleanup did not receive the shared overlay control")
			}
			return fixture.cleanup, nil
		},
		prepareRelay: fixture.prepareRelay,
		newObserver:  fixture.newObserver,
	}
}

func (fixture *desktopCompositionFixture) prepareRelay(config usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
	fixture.calls = append(fixture.calls, "relay")
	sequencer, err := config.OpenSequencer("vibeone-relay")
	if err != nil || sequencer == nil {
		fixture.t.Fatalf("OpenSequencer() = %#v, %v", sequencer, err)
	}
	return usageRuntime.RelayRealtimeComponents{Queue: fixture.queue, Lease: fixture.lease, Hook: fixture.hook}, nil
}

func (fixture *desktopCompositionFixture) newObserver(queue *realtime.RelayQueue, lease relay.UsageSequenceLease) (*relay.UsageObserver, error) {
	fixture.calls = append(fixture.calls, "observer")
	if queue != fixture.queue || lease != (relay.UsageSequenceLease(fixture.lease)) {
		fixture.t.Fatalf("observer inputs queue=%p lease=%#v", queue, lease)
	}
	return relay.NewUsageObserver(queue, lease)
}

func desktopUsageForLifecycleTest(t *testing.T) (*DesktopUsage, *desktopHookStub, *context.Context) {
	t.Helper()
	hook := &desktopHookStub{}
	client, err := agent.NewClient(agent.ClientConfig{Paths: missingDesktopIPCPaths(t)})
	if err != nil {
		t.Fatal(err)
	}
	captured := new(context.Context)
	desktop := &DesktopUsage{
		client: client, cleanup: &agent.Cleanup{}, relayHook: hook,
		newUsageService: func(config bridge.UsageServiceConfig) (*bridge.UsageService, error) {
			*captured = config.Context
			config.Emitter = nil
			return bridge.NewUsageService(config)
		},
		newShare: newAnnualShare,
	}
	return desktop, hook, captured
}

func missingDesktopIPCPaths(t *testing.T) agent.IPCPaths {
	t.Helper()
	directory := t.TempDir()
	return agent.IPCPaths{Endpoint: filepath.Join(directory, "missing.sock"), Token: filepath.Join(directory, "missing.token")}
}

func desktopPreparedRelay(config usageRuntime.RelayRealtimeConfig) (usageRuntime.RelayRealtimeComponents, error) {
	sequencer, err := config.OpenSequencer("vibeone-relay")
	if err != nil {
		return usageRuntime.RelayRealtimeComponents{}, err
	}
	lease, err := sequencer.RelayLease()
	return usageRuntime.RelayRealtimeComponents{Queue: realtime.NewRelayQueue(1), Lease: lease, Hook: &desktopHookStub{}}, err
}

func desktopOpenSequencer(string) (usageRuntime.RelaySequencer, error) {
	return &desktopSequencerStub{lease: realtime.RelaySequenceLease{ProducerID: "desktop", Start: 1, End: 4}}, nil
}

type desktopOverlayStub struct{}

func (*desktopOverlayStub) RestoreUsageOverlays(context.Context) error { return nil }
func (*desktopOverlayStub) ComposeExternal(_ overlay.Source, apply, _ func() error) error {
	return apply()
}

type desktopSequencerStub struct{ lease realtime.RelaySequenceLease }

func (sequencer *desktopSequencerStub) RelayLease() (realtime.RelaySequenceLease, error) {
	return sequencer.lease, nil
}

type desktopHookStub struct {
	calls          []string
	startErr       error
	shutdownErr    error
	beforeShutdown func()
}

func (hook *desktopHookStub) Start(context.Context) error {
	hook.calls = append(hook.calls, "start")
	return hook.startErr
}
func (hook *desktopHookStub) Shutdown(context.Context) error {
	hook.calls = append(hook.calls, "shutdown")
	if hook.beforeShutdown != nil {
		hook.beforeShutdown()
	}
	return hook.shutdownErr
}
