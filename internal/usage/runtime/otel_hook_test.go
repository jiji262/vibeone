package runtime

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestOTelHookAppliesOverlayOnlyAfterReceiverReady(t *testing.T) {
	order := &orderedCalls{}
	receiver := newReceiverStub(order)
	overlay := &overlayStub{order: order}
	poller := &rawPollerStub{polled: make(chan struct{}, 1)}
	hook, err := NewOTelHook(OTelHookConfig{
		Receiver: receiver, Listen: loopbackListener, Overlay: overlay, RawBody: poller,
		Health: NewRuntimeHealth(), PollInterval: time.Millisecond, StartupTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-poller.polled:
	case <-time.After(time.Second):
		t.Fatal("raw body poller did not start")
	}
	shutdownHook(t, hook)
	shutdownHook(t, hook)
	if got := order.snapshot(); len(got) < 3 || got[0] != "serve" || got[1] != "apply" || got[len(got)-1] != "restore" {
		t.Fatalf("lifecycle order = %v", got)
	}
	if overlay.restores != 1 {
		t.Fatalf("overlay restores = %d, want idempotent 1", overlay.restores)
	}
}

func TestOTelHookDoesNotApplyOverlayWhenPreflightBindOrServeFails(t *testing.T) {
	sentinel := errors.New("X-CursorHub-Usage-Token: secret")
	tests := []struct {
		name      string
		preflight func() error
		listen    func() (net.Listener, error)
		receiver  *receiverStub
	}{
		{name: "preflight", preflight: func() error { return sentinel }, listen: loopbackListener, receiver: newReceiverStub(nil)},
		{name: "bind", listen: func() (net.Listener, error) { return nil, sentinel }, receiver: newReceiverStub(nil)},
		{name: "serve", listen: loopbackListener, receiver: failedReceiverStub(sentinel)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			overlay := &overlayStub{}
			hook, err := NewOTelHook(OTelHookConfig{Receiver: test.receiver, Listen: test.listen,
				Overlay: overlay, Preflight: test.preflight, StartupTimeout: 50 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			err = hook.Start(context.Background())
			if err == nil || err.Error() == sentinel.Error() {
				t.Fatalf("Start() error = %v, want sanitized failure", err)
			}
			if overlay.applyCalls != 0 {
				t.Fatalf("overlay apply calls = %d", overlay.applyCalls)
			}
		})
	}
}

func TestFanoutHookRunsIndependentlyAndProjectsHealth(t *testing.T) {
	spool := &fanoutSpoolStub{records: []realtime.FanoutRecord{{FanoutID: "f-1"}}}
	runStarted := make(chan struct{}, 1)
	health := NewRuntimeHealth()
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run: func(ctx context.Context, workerSpool otel.FanoutSpool) {
			_ = workerSpool.Replay(ctx, func(context.Context, realtime.FanoutRecord) error { return nil })
			runStarted <- struct{}{}
			<-ctx.Done()
		},
		Drain:  drainFanoutSpool,
		Health: health,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runStarted:
	case <-time.After(time.Second):
		t.Fatal("fanout worker did not start")
	}
	event := otel.FanoutHealthEvent{State: otel.FanoutDuplicateRisk, DuplicateRisk: true, Error: "upstream secret detail"}
	health.RecordFanout(event)
	time.Sleep(10 * time.Millisecond)
	projected := health.Project(usage.AgentHealth{})
	if projected.FanoutBacklog != 1 || !projected.FanoutDuplicateRisk || projected.LastError == event.Error {
		t.Fatalf("fanout health = %#v", projected)
	}
	shutdownHook(t, hook)
}

func loopbackListener() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }

type orderedCalls struct {
	mu    sync.Mutex
	calls []string
}

func (order *orderedCalls) add(value string) {
	if order == nil {
		return
	}
	order.mu.Lock()
	order.calls = append(order.calls, value)
	order.mu.Unlock()
}

func (order *orderedCalls) snapshot() []string {
	order.mu.Lock()
	defer order.mu.Unlock()
	return append([]string(nil), order.calls...)
}

type receiverStub struct {
	order     *orderedCalls
	ready     atomic.Int32
	serveErr  error
	stop      chan struct{}
	stopOnce  sync.Once
	serveDone chan struct{}
}

func newReceiverStub(order *orderedCalls) *receiverStub {
	return &receiverStub{order: order, stop: make(chan struct{}), serveDone: make(chan struct{})}
}

func failedReceiverStub(err error) *receiverStub {
	return &receiverStub{serveErr: err, stop: make(chan struct{}), serveDone: make(chan struct{})}
}

func (receiver *receiverStub) Serve(net.Listener) error {
	receiver.order.add("serve")
	receiver.ready.Store(1)
	if receiver.serveErr != nil {
		close(receiver.serveDone)
		return receiver.serveErr
	}
	<-receiver.stop
	close(receiver.serveDone)
	return errors.New("server closed")
}

func (receiver *receiverStub) ListenerCount() int { return int(receiver.ready.Load()) }

func (receiver *receiverStub) Shutdown(context.Context) error {
	receiver.stopOnce.Do(func() { close(receiver.stop) })
	return nil
}

type overlayStub struct {
	order                *orderedCalls
	applyCalls, restores int
}

func (overlay *overlayStub) ApplyOTel(context.Context) error {
	overlay.applyCalls++
	overlay.order.add("apply")
	return nil
}

func (overlay *overlayStub) RestoreOTel(context.Context) error {
	overlay.restores++
	overlay.order.add("restore")
	return nil
}

type rawPollerStub struct{ polled chan struct{} }

func (poller *rawPollerStub) Poll(context.Context) error {
	select {
	case poller.polled <- struct{}{}:
	default:
	}
	return nil
}

type fanoutSpoolStub struct {
	mu      sync.Mutex
	records []realtime.FanoutRecord
}

func (spool *fanoutSpoolStub) Replay(ctx context.Context, consume func(context.Context, realtime.FanoutRecord) error) error {
	spool.mu.Lock()
	records := append([]realtime.FanoutRecord(nil), spool.records...)
	spool.mu.Unlock()
	for _, record := range records {
		if err := consume(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (spool *fanoutSpoolStub) Reschedule(context.Context, realtime.FanoutRecord) error { return nil }
func (spool *fanoutSpoolStub) Ack(id string) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	for index, record := range spool.records {
		if record.FanoutID == id {
			spool.records = append(spool.records[:index], spool.records[index+1:]...)
			return nil
		}
	}
	return nil
}
func (spool *fanoutSpoolStub) Close() error { return nil }
func (spool *fanoutSpoolStub) PendingCount() (int64, error) {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return int64(len(spool.records)), nil
}

func drainFanoutSpool(ctx context.Context, spool otel.FanoutSpool) error {
	return spool.Replay(ctx, func(_ context.Context, record realtime.FanoutRecord) error {
		return spool.Ack(record.FanoutID)
	})
}
