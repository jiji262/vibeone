package runtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOTelControllerStartupCallbacksCanReenterController(t *testing.T) {
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		if sequence == 1 {
			return OTelRuntimeChildren{}, errors.New("startup failed")
		}
		return OTelRuntimeChildren{Registration: &controllerHook{}, Receiver: &controllerHook{}}, nil
	}}
	failureResult, recovered := make(chan error, 1), make(chan struct{})
	releaseFailure := make(chan struct{}, 1)
	defer func() {
		select {
		case releaseFailure <- struct{}{}:
		default:
		}
	}()
	var controller *OTelController
	controller = newDegradedOTelControllerWithCallbacks(t, factory, degradedControllerCallbacks{
		failure: func(string, error) {
			failureResult <- controller.SetEnabled(context.Background(), true)
			<-releaseFailure
		},
		recovery: func() { close(recovered) },
	})
	startDone := make(chan error, 1)
	go func() { startDone <- controller.Start(context.Background()) }()
	assertControllerCallbackResult(t, startDone, "Start")
	assertControllerCallbackResult(t, failureResult, "reentrant SetEnabled")
	select {
	case <-recovered:
		t.Fatal("recovery callback ran before failure callback returned")
	case <-time.After(50 * time.Millisecond):
	}
	releaseFailure <- struct{}{}
	select {
	case <-recovered:
	case <-time.After(time.Second):
		t.Fatal("recovery callback did not run")
	}
	if factory.builds != 2 {
		t.Fatalf("runtime builds=%d", factory.builds)
	}
}

func TestOTelControllerBlockingStartupCallbackDoesNotBlockStart(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{}, errors.New("startup failed")
	}}
	controller := newDegradedOTelControllerWithCallbacks(t, factory, degradedControllerCallbacks{
		failure: func(string, error) {
			close(entered)
			<-release
		},
	})
	done := make(chan error, 1)
	go func() { done <- controller.Start(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("failure callback did not start")
	}
	select {
	case err := <-done:
		if err != nil {
			close(release)
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		close(release)
		<-done
		t.Fatal("blocking callback blocked Start")
	}
	close(release)
}

func assertControllerCallbackResult(t *testing.T, result <-chan error, operation string) {
	t.Helper()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("%s error=%v", operation, err)
		}
	case <-time.After(time.Second):
		t.Fatalf("%s timed out", operation)
	}
}
