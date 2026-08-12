package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

func TestOTelControllerStartUsesPersistedSetting(t *testing.T) {
	settings := &controllerSettings{enabled: false}
	factory := &controllerFactory{}
	controller := newTestOTelController(t, settings, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if settings.loads != 1 || factory.builds != 0 {
		t.Fatalf("loads=%d builds=%d", settings.loads, factory.builds)
	}
	if err := controller.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if factory.builds != 0 {
		t.Fatalf("disabled runtime builds=%d", factory.builds)
	}
}

func TestOTelControllerSwitchesFreshRuntimeIdempotently(t *testing.T) {
	settings := &controllerSettings{enabled: true}
	order := &controllerOrder{}
	factory := orderedControllerFactory(order)
	controller := newTestOTelController(t, settings, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertControllerCalls(t, order, "registration-1:start", "receiver-1:start")
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	assertControllerCalls(t, order, "registration-1:start", "receiver-1:start", "receiver-1:stop",
		"registration-1:stop", "registration-2:start", "receiver-2:start", "receiver-2:stop", "registration-2:stop")
}

func TestOTelControllerRollsBackCanceledStartWithFreshBoundedContext(t *testing.T) {
	rollbackState := make(chan error, 1)
	secondStarted := make(chan struct{})
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Receiver: &controllerHook{start: func(ctx context.Context) error {
				close(secondStarted)
				<-ctx.Done()
				return ctx.Err()
			}},
			Registration: &controllerHook{stop: func(ctx context.Context) error {
				_, bounded := ctx.Deadline()
				if !bounded {
					return errors.New("rollback context is unbounded")
				}
				rollbackState <- ctx.Err()
				return nil
			}},
		}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- controller.SetEnabled(ctx, true) }()
	<-secondStarted
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("SetEnabled() error=%v", err)
	}
	if state := <-rollbackState; state != nil {
		t.Fatalf("rollback inherited cancellation: %v", state)
	}
	if err := controller.SetEnabled(context.Background(), false); err != nil {
		t.Fatalf("rollback did not leave controller disabled: %v", err)
	}
}

func TestOTelControllerShutdownIsTerminal(t *testing.T) {
	order := &controllerOrder{}
	factory := orderedControllerFactory(order)
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); !errors.Is(err, ErrOTelControllerShutdown) {
		t.Fatalf("SetEnabled after shutdown error=%v", err)
	}
	if err := controller.Start(context.Background()); !errors.Is(err, ErrOTelControllerShutdown) {
		t.Fatalf("Start after shutdown error=%v", err)
	}
	assertControllerCalls(t, order, "registration-1:start", "receiver-1:start", "receiver-1:stop", "registration-1:stop")
}

func TestOTelControllerShutdownRetriesFailedChildCleanup(t *testing.T) {
	stopCalls := 0
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Receiver: &controllerHook{},
			Registration: &controllerHook{stop: func(context.Context) error {
				stopCalls++
				if stopCalls == 1 {
					return errors.New("temporary stop failure")
				}
				return nil
			}},
		}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Shutdown(context.Background()); err == nil {
		t.Fatal("first Shutdown() succeeded")
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stopCalls != 2 {
		t.Fatalf("registration shutdown calls=%d, want retry", stopCalls)
	}
}

func TestOTelControllerRollsBackChildWhoseStartPartiallyFails(t *testing.T) {
	stopCalls := 0
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Receiver: &controllerHook{
				start: func(context.Context) error { return errors.New("partial start") },
				stop:  func(context.Context) error { stopCalls++; return nil },
			},
			Registration: &controllerHook{},
		}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err == nil {
		t.Fatal("Start() succeeded")
	}
	if stopCalls != 1 {
		t.Fatalf("partially started child shutdown calls=%d", stopCalls)
	}
}

func TestOTelControllerRejectsAlreadyCanceledContextsBeforeMutation(t *testing.T) {
	for range 64 {
		settings := &controllerSettings{}
		controller := newTestOTelController(t, settings, orderedControllerFactory(&controllerOrder{}))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := controller.Start(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Start() error=%v", err)
		}
		if settings.loads != 0 {
			t.Fatalf("canceled Start() loaded settings %d times", settings.loads)
		}
	}
}

func TestOTelControllerDoesNotEnableAfterLifecycleCancellation(t *testing.T) {
	factory := orderedControllerFactory(&controllerOrder{})
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	lifecycleCtx, cancel := context.WithCancel(context.Background())
	if err := controller.Start(lifecycleCtx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := controller.SetEnabled(context.Background(), true); !errors.Is(err, context.Canceled) {
		t.Fatalf("SetEnabled() error=%v", err)
	}
	if factory.builds != 0 {
		t.Fatalf("runtime builds after lifecycle cancellation=%d", factory.builds)
	}
}

func TestOTelControllerValidatesDependenciesAndChildren(t *testing.T) {
	if _, err := NewOTelController(OTelControllerConfig{}); err == nil {
		t.Fatal("NewOTelController() accepted missing dependencies")
	}
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err == nil {
		t.Fatal("Start() accepted nil runtime children")
	}
}

func newTestOTelController(t *testing.T, settings OTelSettingsLoader, factory OTelRuntimeFactory) *OTelController {
	t.Helper()
	controller, err := NewOTelController(OTelControllerConfig{
		Settings: settings, Factory: factory, RollbackTimeout: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return controller
}

type controllerSettings struct {
	mu      sync.Mutex
	enabled bool
	loads   int
	err     error
}

func (settings *controllerSettings) Load(ctx context.Context) (usageService.SettingsSnapshot, error) {
	settings.mu.Lock()
	defer settings.mu.Unlock()
	settings.loads++
	value := usage.DefaultSettings()
	value.OTelEnabled = settings.enabled
	return usageService.SettingsSnapshot{Settings: value, Exists: true}, settings.err
}

type controllerFactory struct {
	mu     sync.Mutex
	builds int
	build  func(context.Context, int) (OTelRuntimeChildren, error)
}

func (factory *controllerFactory) NewRuntime(ctx context.Context) (OTelRuntimeChildren, error) {
	factory.mu.Lock()
	factory.builds++
	build, sequence := factory.build, factory.builds
	factory.mu.Unlock()
	if build == nil {
		return OTelRuntimeChildren{}, errors.New("unexpected runtime build")
	}
	return build(ctx, sequence)
}

func orderedControllerFactory(order *controllerOrder) *controllerFactory {
	return &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Receiver:     orderedControllerHook(order, "receiver", sequence),
			Registration: orderedControllerHook(order, "registration", sequence),
		}, nil
	}}
}

type controllerHook struct {
	start func(context.Context) error
	stop  func(context.Context) error
}

func (hook *controllerHook) Start(ctx context.Context) error {
	if hook.start != nil {
		return hook.start(ctx)
	}
	return nil
}

func (hook *controllerHook) Shutdown(ctx context.Context) error {
	if hook.stop != nil {
		return hook.stop(ctx)
	}
	return nil
}

var _ agent.LifecycleHook = (*OTelController)(nil)
var _ usageService.OTelControl = (*OTelController)(nil)
