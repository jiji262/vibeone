package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestOTelControllerSerializesConcurrentEnable(t *testing.T) {
	factory := orderedControllerFactory(&controllerOrder{})
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	errorsSeen := make(chan error, 16)
	for range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			errorsSeen <- controller.SetEnabled(context.Background(), true)
		}()
	}
	group.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		if err != nil {
			t.Fatal(err)
		}
	}
	if factory.builds != 1 {
		t.Fatalf("runtime builds=%d, want 1", factory.builds)
	}
}

func TestOTelControllerWaitingMutationHonorsContext(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	factory := &controllerFactory{build: func(context.Context, int) (OTelRuntimeChildren, error) {
		return OTelRuntimeChildren{
			Receiver: &controllerHook{start: func(context.Context) error {
				close(entered)
				<-release
				return nil
			}},
			Registration: &controllerHook{},
		}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- controller.SetEnabled(context.Background(), true) }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := controller.SetEnabled(ctx, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting SetEnabled() error=%v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestOTelControllerFailedDisableRestoresFreshRuntime(t *testing.T) {
	stopCalls, rollbackLive := 0, false
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		if sequence > 1 {
			return OTelRuntimeChildren{Receiver: &controllerHook{}, Registration: &controllerHook{}}, nil
		}
		registration := &controllerHook{stop: func(ctx context.Context) error {
			stopCalls++
			if stopCalls == 1 {
				<-ctx.Done()
				return ctx.Err()
			}
			_, bounded := ctx.Deadline()
			rollbackLive = bounded && ctx.Err() == nil
			return nil
		}}
		return OTelRuntimeChildren{Receiver: &controllerHook{}, Registration: registration}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := controller.SetEnabled(ctx, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SetEnabled(false) error=%v", err)
	}
	if !rollbackLive || factory.builds != 2 {
		t.Fatalf("rollback live=%t runtime builds=%d", rollbackLive, factory.builds)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil || factory.builds != 2 {
		t.Fatalf("restored runtime err=%v builds=%d", err, factory.builds)
	}
}

func TestOTelControllerEnableReplacesCanceledResidualGeneration(t *testing.T) {
	receiverStops, registrationStops := 0, 0
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		receiver, registration := &controllerHook{}, &controllerHook{}
		if sequence == 1 {
			receiver.stop = func(context.Context) error {
				receiverStops++
				if receiverStops < 3 {
					return errors.New("temporary stop failure")
				}
				return nil
			}
			registration.stop = func(context.Context) error {
				registrationStops++
				return nil
			}
		}
		return OTelRuntimeChildren{Receiver: receiver, Registration: registration}, nil
	}}
	controller := newTestOTelController(t, &controllerSettings{}, factory)
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), false); err == nil {
		t.Fatal("SetEnabled(false) succeeded")
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if factory.builds != 2 || receiverStops != 3 || registrationStops != 1 {
		t.Fatalf("runtime builds=%d residual stops=%d/%d", factory.builds, receiverStops, registrationStops)
	}
}

func TestOTelControllerDisableUsesFreshContextForRestart(t *testing.T) {
	stopCalls := 0
	factory := &controllerFactory{build: func(_ context.Context, sequence int) (OTelRuntimeChildren, error) {
		registration := &controllerHook{}
		if sequence == 1 {
			registration.stop = func(ctx context.Context) error {
				stopCalls++
				if stopCalls == 1 {
					return errors.New("temporary stop failure")
				}
				<-ctx.Done()
				return nil
			}
		}
		return OTelRuntimeChildren{Receiver: &controllerHook{}, Registration: registration}, nil
	}}
	controller, err := NewOTelController(OTelControllerConfig{
		Settings: &controllerSettings{}, Factory: factory, RollbackTimeout: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(context.Background(), false); err == nil {
		t.Fatal("SetEnabled(false) succeeded")
	}
	if err := controller.SetEnabled(context.Background(), true); err != nil || factory.builds != 2 {
		t.Fatalf("restored runtime err=%v builds=%d", err, factory.builds)
	}
}

type controllerOrder struct {
	mu    sync.Mutex
	calls []string
}

func (order *controllerOrder) add(value string) {
	order.mu.Lock()
	order.calls = append(order.calls, value)
	order.mu.Unlock()
}

func (order *controllerOrder) snapshot() []string {
	order.mu.Lock()
	defer order.mu.Unlock()
	return append([]string(nil), order.calls...)
}

func orderedControllerHook(order *controllerOrder, name string, sequence int) *controllerHook {
	prefix := fmt.Sprintf("%s-%d", name, sequence)
	return &controllerHook{
		start: func(context.Context) error { order.add(prefix + ":start"); return nil },
		stop:  func(context.Context) error { order.add(prefix + ":stop"); return nil },
	}
}

func assertControllerCalls(t *testing.T, order *controllerOrder, want ...string) {
	t.Helper()
	got := order.snapshot()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls=%v, want %v", got, want)
	}
}
