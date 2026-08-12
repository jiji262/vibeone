package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestFanoutShutdownDrainsReceiverFinalAppend(t *testing.T) {
	var delivered atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		delivered.Add(1)
	}))
	defer server.Close()
	spool := newStrictFanoutSpool()
	worker := otel.NewFanout(otel.FanoutOptions{Health: NewRuntimeHealth()})
	hook := newDrainingFanoutHook(t, spool, worker, time.Second)
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	hook.worker.cancelRun()
	select {
	case <-hook.worker.done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("fanout run did not stop")
	}
	spool.Append(testFanoutRecord(server.URL))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := hook.Shutdown(ctx)
	if err != nil {
		t.Fatalf("Shutdown() error=%v delivered=%d pending=%d", err, delivered.Load(), spool.Pending())
	}
	if delivered.Load() != 1 || spool.Pending() != 0 || !spool.Closed() {
		t.Fatalf("delivered=%d pending=%d closed=%t", delivered.Load(), spool.Pending(), spool.Closed())
	}
}

func TestFanoutShutdownDeadlineRetainsPendingHealth(t *testing.T) {
	var available atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		if !available.Load() {
			writer.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	spool := newStrictFanoutSpool()
	spool.Append(testFanoutRecord(server.URL))
	health := NewRuntimeHealth()
	worker := otel.NewFanout(otel.FanoutOptions{Health: health, AttemptTimeout: 10 * time.Millisecond})
	hook := newDrainingFanoutHook(t, spool, worker, 20*time.Millisecond)
	hook.config.Health = health
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := hook.Shutdown(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown() error = %v", err)
	}
	if spool.Pending() != 1 || spool.Closed() || health.Project(usage.AgentHealth{}).FanoutBacklog != 1 {
		t.Fatalf("pending=%d closed=%t health=%#v", spool.Pending(), spool.Closed(), health.Project(usage.AgentHealth{}))
	}
	available.Store(true)
	spool.MakeDue()
	shutdownHook(t, hook)
	if spool.Pending() != 0 || !spool.Closed() {
		t.Fatalf("retry pending=%d closed=%t", spool.Pending(), spool.Closed())
	}
}

func newDrainingFanoutHook(t *testing.T, spool *strictFanoutSpool, worker *otel.Fanout, timeout time.Duration) *FanoutHook {
	t.Helper()
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run:       worker.Run, Drain: worker.Drain, FinalDrainTimeout: timeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	return hook
}

func testFanoutRecord(endpoint string) realtime.FanoutRecord {
	return realtime.FanoutRecord{FanoutID: "http" + endpoint, Signal: "logs", Protocol: "http", Endpoint: endpoint,
		Body: []byte("otlp"), ContentType: "application/x-protobuf", ContentEncoding: "gzip",
		Headers: http.Header{"Authorization": {"Bearer original-upstream"}, "content-encoding": {"br"},
			"x-cursorhub-fanout-hop": {"0"}, "X-CursorHub-Usage-Token": {"local-secret"}},
		TLS: realtime.TLSSnapshot{InsecureSkipVerify: true}}
}

type strictFanoutSpool struct {
	mu      sync.Mutex
	records map[string]realtime.FanoutRecord
	closed  bool
}

func newStrictFanoutSpool() *strictFanoutSpool {
	return &strictFanoutSpool{records: make(map[string]realtime.FanoutRecord)}
}
func (spool *strictFanoutSpool) Append(record realtime.FanoutRecord) {
	spool.mu.Lock()
	spool.records[record.FanoutID] = record
	spool.mu.Unlock()
}
func (spool *strictFanoutSpool) Replay(ctx context.Context, consume func(context.Context, realtime.FanoutRecord) error) error {
	spool.mu.Lock()
	if spool.closed {
		spool.mu.Unlock()
		return errors.New("replay after close")
	}
	records := make([]realtime.FanoutRecord, 0, len(spool.records))
	for _, record := range spool.records {
		records = append(records, record)
	}
	spool.mu.Unlock()
	for _, record := range records {
		if err := consume(ctx, record); err != nil {
			return err
		}
	}
	return nil
}
func (spool *strictFanoutSpool) Reschedule(_ context.Context, record realtime.FanoutRecord) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.closed {
		return errors.New("reschedule after close")
	}
	spool.records[record.FanoutID] = record
	return nil
}
func (spool *strictFanoutSpool) Ack(id string) error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.closed {
		return errors.New("ack after close")
	}
	delete(spool.records, id)
	return nil
}
func (spool *strictFanoutSpool) PendingCount() (int64, error) {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return int64(len(spool.records)), nil
}
func (spool *strictFanoutSpool) Close() error {
	spool.mu.Lock()
	spool.closed = true
	spool.mu.Unlock()
	return nil
}
func (spool *strictFanoutSpool) MakeDue() {
	spool.mu.Lock()
	for id, record := range spool.records {
		record.NextAttempt = time.Time{}
		spool.records[id] = record
	}
	spool.mu.Unlock()
}
func (spool *strictFanoutSpool) Pending() int {
	pending, _ := spool.PendingCount()
	return int(pending)
}
func (spool *strictFanoutSpool) Closed() bool {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	return spool.closed
}

func TestFanoutShutdownRetriesCloseFailure(t *testing.T) {
	spool := &closeRetryFanoutSpool{strictFanoutSpool: newStrictFanoutSpool(), failures: 1}
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run:       func(context.Context, otel.FanoutSpool) {}, Drain: func(context.Context, otel.FanoutSpool) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := hook.Shutdown(context.Background()); err == nil || spool.Closed() {
		t.Fatalf("first shutdown error=%v closed=%t", err, spool.Closed())
	}
	if got := hook.config.Health.Project(usage.AgentHealth{}); got.LastError != "fanout_spool_close_failed" {
		t.Fatalf("first close health = %#v", got)
	}
	if err := hook.Shutdown(context.Background()); err != nil || !spool.Closed() {
		t.Fatalf("retry shutdown error=%v closed=%t", err, spool.Closed())
	}
	if got := hook.config.Health.Project(usage.AgentHealth{}); got.LastError != "" {
		t.Fatalf("retry close health = %#v", got)
	}
}

type closeRetryFanoutSpool struct {
	*strictFanoutSpool
	failures int
}

func (spool *closeRetryFanoutSpool) Close() error {
	spool.mu.Lock()
	defer spool.mu.Unlock()
	if spool.failures > 0 {
		spool.failures--
		return errors.New("close interrupted")
	}
	spool.closed = true
	return nil
}

func TestFanoutTimeoutFinalizerWaitsForHealthWorkerBeforeClose(t *testing.T) {
	spool := newCloseRaceFanoutSpool()
	releaseRun := make(chan struct{})
	hook, err := NewFanoutHook(FanoutHookConfig{
		OpenSpool: func() (RuntimeFanoutSpool, error) { return spool, nil },
		Run:       func(context.Context, otel.FanoutSpool) { <-releaseRun },
		Drain:     func(context.Context, otel.FanoutSpool) error { return nil }, HealthInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	spool.blockNextPending.Store(true)
	select {
	case <-spool.pendingEntered:
	case <-time.After(time.Second):
		t.Fatal("health worker did not enter PendingCount")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := hook.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown error = %v", err)
	}
	close(releaseRun)
	time.Sleep(10 * time.Millisecond)
	if spool.Closed() {
		t.Fatal("spool closed before health worker completed")
	}
	close(spool.releasePending)
	waitForFanoutClose(t, spool)
}

func waitForFanoutClose(t *testing.T, spool *closeRaceFanoutSpool) {
	t.Helper()
	deadline := time.After(time.Second)
	for !spool.Closed() {
		select {
		case <-deadline:
			t.Fatal("finalizer did not close spool")
		case <-time.After(time.Millisecond):
		}
	}
}

type closeRaceFanoutSpool struct {
	*strictFanoutSpool
	blockNextPending atomic.Bool
	pendingEntered   chan struct{}
	releasePending   chan struct{}
}

func newCloseRaceFanoutSpool() *closeRaceFanoutSpool {
	return &closeRaceFanoutSpool{strictFanoutSpool: newStrictFanoutSpool(),
		pendingEntered: make(chan struct{}), releasePending: make(chan struct{})}
}
func (spool *closeRaceFanoutSpool) PendingCount() (int64, error) {
	if spool.blockNextPending.Swap(false) {
		close(spool.pendingEntered)
		<-spool.releasePending
	}
	return spool.strictFanoutSpool.PendingCount()
}
