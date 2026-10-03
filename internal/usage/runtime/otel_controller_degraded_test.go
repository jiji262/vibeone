package runtime

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestOTelControllerDegradedFactoryFailureRetriesAndRecoversHealth(t *testing.T) {
	health := NewRuntimeHealth()
	failureCode := ""
	failureCalls := 0
	failureRecorded, recoveryRecorded := make(chan struct{}, 1), make(chan struct{}, 1)
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		if sequence == 1 {
			return OTelRuntimeChildren{}, errors.New("TOKEN=secret factory failure")
		}
		return OTelRuntimeChildren{Registration: &controllerHook{}, Receiver: &controllerHook{}}, nil
	}}
	controller := newDegradedOTelControllerWithCallbacks(t, factory, degradedControllerCallbacks{
		failure: func(code string, _ error) {
			failureCode = code
			failureCalls++
			health.RecordOTelStartupFailure(code)
			failureRecorded <- struct{}{}
		},
		recovery: func() {
			health.ClearOTelStartupFailure()
			recoveryRecorded <- struct{}{}
		},
	})
	if err := controller.Start(context.Background()); err != nil {
		t.Fatalf("degraded Start() error=%v", err)
	}
	assertControllerNotification(t, failureRecorded, "startup failure")
	assertDegradedStartupHealth(t, health, failureCode)
	assertDegradedControllerState(t, controller)
	if err := controller.Start(context.Background()); err != nil || failureCalls != 1 || factory.builds != 1 {
		t.Fatalf("idempotent degraded Start() err=%v failures=%d builds=%d", err, failureCalls, factory.builds)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	assertControllerNotification(t, recoveryRecorded, "startup recovery")
	if projected := health.Project(usage.AgentHealth{}); projected.LastError != "" {
		t.Fatalf("recovered health=%#v", projected)
	}
	if factory.builds != 2 {
		t.Fatalf("runtime builds=%d", factory.builds)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); !errors.Is(err, ErrOTelControllerShutdown) {
		t.Fatalf("post-shutdown enable error=%v", err)
	}
}

func TestOTelControllerFactoryFailureIsStrictByDefault(t *testing.T) {
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{}, errors.New("factory failed")
	}}
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err == nil {
		t.Fatal("strict Start() hid factory failure")
	}
}

func TestOTelControllerDegradedBindFailureRollsBackWithoutOverlay(t *testing.T) {
	registrationStops := 0
	receiver, overlay := &degradedReceiver{}, &degradedOverlay{}
	bindHook, err := NewOTelHook(OTelHookConfig{
		Receiver: receiver, Overlay: overlay,
		Listen:         func() (net.Listener, error) { return nil, errors.New("bind HOST secret failed") },
		StartupTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		if sequence > 1 {
			return OTelRuntimeChildren{Registration: &controllerHook{}, Receiver: &controllerHook{}}, nil
		}
		return OTelRuntimeChildren{
			Registration: &controllerHook{stop: func(context.Context) error { registrationStops++; return nil }},
			Receiver:     bindHook,
		}, nil
	}}
	controller := newDegradedOTelController(t, factory, NewRuntimeHealth())
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if overlay.applies != 0 || registrationStops != 1 || receiver.shutdowns != 1 {
		t.Fatalf("overlay=%d rollback receiver=%d registration=%d", overlay.applies, receiver.shutdowns, registrationStops)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

type degradedReceiver struct{ shutdowns int }

func (*degradedReceiver) Serve(net.Listener) error                { return errors.New("unexpected Serve") }
func (*degradedReceiver) ListenerCount() int                      { return 0 }
func (receiver *degradedReceiver) Shutdown(context.Context) error { receiver.shutdowns++; return nil }

type degradedOverlay struct{ applies int }

func (overlay *degradedOverlay) ApplyOTel(context.Context) error { overlay.applies++; return nil }
func (*degradedOverlay) RestoreOTel(context.Context) error       { return nil }

func TestOTelControllerDegradedStartDoesNotHideResidualCleanupFailure(t *testing.T) {
	receiverStops, registrationStops := 0, 0
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Registration: &controllerHook{stop: func(context.Context) error { registrationStops++; return nil }},
			Receiver: &controllerHook{
				start: func(context.Context) error { return errors.New("receiver start failed") },
				stop: func(context.Context) error {
					receiverStops++
					if receiverStops == 1 {
						return errors.New("receiver cleanup failed")
					}
					return nil
				},
			},
		}, nil
	}}
	failures := 0
	controller := newDegradedOTelControllerWithCallbacks(t, factory,
		degradedControllerCallbacks{failure: func(string, error) { failures++ }})
	if err := controller.Start(context.Background()); err == nil {
		t.Fatal("Start() hid residual cleanup failure")
	}
	if failures != 0 || registrationStops != 1 {
		t.Fatalf("failure callbacks=%d registration stops=%d", failures, registrationStops)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if receiverStops != 2 || registrationStops != 1 {
		t.Fatalf("shutdown cleanup receiver=%d registration=%d", receiverStops, registrationStops)
	}
}

func TestOTelControllerDegradedStartDoesNotSwallowCallerCancellation(t *testing.T) {
	receiverStarted := make(chan struct{})
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Registration: &controllerHook{},
			Receiver: &controllerHook{start: func(ctx context.Context) error {
				close(receiverStarted)
				<-ctx.Done()
				return ctx.Err()
			}},
		}, nil
	}}
	failures := 0
	controller := newDegradedOTelControllerWithCallbacks(t, factory,
		degradedControllerCallbacks{failure: func(string, error) { failures++ }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- controller.Start(ctx) }()
	<-receiverStarted
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Start() error=%v", err)
	}
	if failures != 0 {
		t.Fatalf("cancellation recorded degraded failure %d times", failures)
	}
}

func TestOTelControllerDegradedRetryStillReportsOperationFailure(t *testing.T) {
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{}, errors.New("runtime unavailable")
	}}
	failures, recoveries := 0, 0
	failureRecorded := make(chan struct{}, 1)
	controller := newDegradedOTelControllerWithCallbacks(t, factory, degradedControllerCallbacks{
		failure:  func(string, error) { failures++; failureRecorded <- struct{}{} },
		recovery: func() { recoveries++ },
	})
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertControllerNotification(t, failureRecorded, "startup failure")
	if err := controller.SetEnabled(context.Background(), true); err == nil {
		t.Fatal("SetEnabled(true) hid runtime failure")
	}
	if failures != 1 || recoveries != 0 || factory.builds != 2 {
		t.Fatalf("failures=%d recoveries=%d builds=%d", failures, recoveries, factory.builds)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); !errors.Is(err, ErrOTelControllerShutdown) {
		t.Fatalf("post-shutdown retry error=%v", err)
	}
}

func newDegradedOTelController(t *testing.T, factory OTelRuntimeFactory, health *RuntimeHealth) *OTelController {
	t.Helper()
	return newDegradedOTelControllerWithCallbacks(t, factory, degradedControllerCallbacks{
		failure: func(code string, _ error) { health.RecordOTelStartupFailure(code) }, recovery: health.ClearOTelStartupFailure,
	})
}

func assertControllerNotification(t *testing.T, notification <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-notification:
	case <-time.After(time.Second):
		t.Fatalf("%s callback did not run", name)
	}
}

func assertDegradedStartupHealth(t *testing.T, health *RuntimeHealth, failureCode string) {
	t.Helper()
	projected := health.Project(usage.AgentHealth{})
	if failureCode != OTelStartupFailureCode || projected.LastError != OTelStartupFailureCode ||
		strings.Contains(failureCode, "secret") {
		t.Fatalf("failure code=%q startup health=%#v", failureCode, projected)
	}
}

func assertDegradedControllerState(t *testing.T, controller *OTelController) {
	t.Helper()
	if !controller.started || controller.lifecycleCtx.Err() != nil || controller.generation != nil {
		t.Fatalf("degraded state started=%t lifecycle=%v generation=%v",
			controller.started, controller.lifecycleCtx.Err(), controller.generation)
	}
}
