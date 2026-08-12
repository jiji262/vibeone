package runtime

import (
	"context"
	"errors"
	"testing"
)

func TestOTelControllerStartsRegistrationBeforeReceiverAndStopsInReverse(t *testing.T) {
	order := &controllerOrder{}
	children := OTelRuntimeChildren{
		Registration: &controllerHook{
			start: func(context.Context) error { order.add("registration:start"); return nil },
			stop:  func(context.Context) error { order.add("registration:stop"); return nil },
		},
		Receiver: &controllerHook{
			start: func(context.Context) error { order.add("receiver:start"); return nil },
			stop:  func(context.Context) error { order.add("receiver:stop"); return nil },
		},
	}
	factory := OTelRuntimeFactoryFunc(func(context.Context) (OTelRuntimeChildren, error) { return children, nil })
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertControllerCalls(t, order, "registration:start", "receiver:start", "receiver:stop", "registration:stop")
}

func TestOTelControllerReleasesRegistrationAfterReceiverCleanupError(t *testing.T) {
	receiverFailure := errors.New("receiver cleanup failed")
	receiverStops, registrationStops := 0, 0
	children := OTelRuntimeChildren{
		Registration: &controllerHook{stop: func(context.Context) error { registrationStops++; return nil }},
		Receiver: &controllerHook{stop: func(context.Context) error {
			receiverStops++
			if receiverStops == 1 {
				return receiverFailure
			}
			return nil
		}},
	}
	factory := OTelRuntimeFactoryFunc(func(context.Context) (OTelRuntimeChildren, error) { return children, nil })
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.Shutdown(context.Background()); !errors.Is(err, receiverFailure) {
		t.Fatalf("first Shutdown() error=%v", err)
	}
	if receiverStops != 1 || registrationStops != 1 {
		t.Fatalf("first cleanup receiver=%d registration=%d", receiverStops, registrationStops)
	}
	if err := controller.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if receiverStops != 2 || registrationStops != 1 {
		t.Fatalf("retry cleanup receiver=%d registration=%d", receiverStops, registrationStops)
	}
}

func TestOTelControllerJoinsReceiverAndRegistrationCleanupErrors(t *testing.T) {
	receiverFailure := errors.New("receiver cleanup failed")
	registrationFailure := errors.New("registration cleanup failed")
	children := OTelRuntimeChildren{
		Registration: &controllerHook{stop: func(context.Context) error { return registrationFailure }},
		Receiver:     &controllerHook{stop: func(context.Context) error { return receiverFailure }},
	}
	factory := OTelRuntimeFactoryFunc(func(context.Context) (OTelRuntimeChildren, error) { return children, nil })
	controller := newTestOTelController(t, &controllerSettings{enabled: true}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := controller.Shutdown(context.Background())
	if !errors.Is(err, receiverFailure) || !errors.Is(err, registrationFailure) {
		t.Fatalf("Shutdown() error=%v", err)
	}
}
