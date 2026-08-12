package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestOutboxRegistryTreatsNonOTelCaptureAsReady(t *testing.T) {
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	ready, err := registry.EnsureBeforeAck(context.Background(), runtimeEnvelope(1))
	if err != nil || !ready {
		t.Fatalf("EnsureBeforeAck(non-OTel) = %t, %v", ready, err)
	}
}

func TestOutboxRegistryKeepsOTelCapturePendingUntilPlannerRegisters(t *testing.T) {
	health := NewRuntimeHealth()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Health: health})
	envelope := otelRuntimeEnvelope(2)
	ready, err := registry.EnsureBeforeAck(context.Background(), envelope)
	if ready || !errors.Is(err, ErrOutboxPlannerUnavailable) {
		t.Fatalf("EnsureBeforeAck(no planner) = %t, %v", ready, err)
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != OutboxPlannerUnavailableCode {
		t.Fatalf("health code = %q", got)
	}
	planner := &outboxPlannerStub{}
	if _, err := registry.Register(planner); err != nil {
		t.Fatal(err)
	}
	ready, err = registry.EnsureBeforeAck(context.Background(), envelope)
	if err != nil || !ready || planner.calls != 1 {
		t.Fatalf("EnsureBeforeAck(registered) = %t, %v calls=%d", ready, err, planner.calls)
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != "" {
		t.Fatalf("recovered health code = %q", got)
	}
}

func TestOutboxRegistryPersistsTerminalDiagnosticBeforeReady(t *testing.T) {
	secret := "https://collector.example/PAYLOAD Authorization: TOKEN"
	diagnostics := &outboxDiagnosticStub{failures: 1, err: errors.New(secret)}
	registry := NewOutboxRegistry(OutboxRegistryConfig{Diagnostics: diagnostics})
	if _, err := registry.Register(&outboxPlannerStub{err: otel.ErrFanoutCaptureInvalid}); err != nil {
		t.Fatal(err)
	}
	envelope := otelRuntimeEnvelope(3)
	envelope.Headers = make(map[string][]string)
	envelope.Headers.Set("Authorization", "Bearer TOKEN")
	envelope.Payload = []byte(secret)
	ready, err := registry.EnsureBeforeAck(context.Background(), envelope)
	if ready || !errors.Is(err, ErrOutboxDiagnosticPersist) {
		t.Fatalf("first EnsureBeforeAck() = %t, %v", ready, err)
	}
	ready, err = registry.EnsureBeforeAck(context.Background(), envelope)
	if err != nil || !ready || len(diagnostics.events) != 2 {
		t.Fatalf("second EnsureBeforeAck() = %t, %v events=%d", ready, err, len(diagnostics.events))
	}
	for _, event := range diagnostics.events {
		serialized := event.Code + event.FanoutID + event.DestinationID + event.Source + event.Signal + event.Protocol
		for _, unsafe := range []string{"collector.example", "PAYLOAD", "Authorization", "TOKEN"} {
			if strings.Contains(serialized, unsafe) {
				t.Fatalf("diagnostic leaked %q: %#v", unsafe, event)
			}
		}
	}
}

func TestOutboxRegistryRetryableFailureIsSafeAndNotReady(t *testing.T) {
	health := NewRuntimeHealth()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Health: health})
	secret := "endpoint=https://secret.example header=Authorization body=PAYLOAD"
	if _, err := registry.Register(&outboxPlannerStub{err: errors.New(secret)}); err != nil {
		t.Fatal(err)
	}
	ready, err := registry.EnsureBeforeAck(context.Background(), otelRuntimeEnvelope(4))
	if ready || !errors.Is(err, ErrOutboxRetryable) || strings.Contains(err.Error(), secret) {
		t.Fatalf("EnsureBeforeAck(retryable) = %t, %v", ready, err)
	}
	got := health.Project(usage.AgentHealth{}).LastError
	if got != OutboxRetryableCode || strings.Contains(got, "secret") {
		t.Fatalf("health code = %q", got)
	}
}

func TestOutboxRegistrySnapshotMismatchIsRetryableWithSafeHealthCode(t *testing.T) {
	health := NewRuntimeHealth()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Health: health})
	if _, err := registry.Register(&outboxPlannerStub{err: otel.ErrFanoutSnapshotUnavailable}); err != nil {
		t.Fatal(err)
	}
	ready, err := registry.EnsureBeforeAck(context.Background(), otelRuntimeEnvelope(8))
	if ready || !errors.Is(err, ErrOutboxRetryable) ||
		!errors.Is(err, ErrOutboxSnapshotUnavailable) {
		t.Fatalf("EnsureBeforeAck(snapshot mismatch) = %t, %v", ready, err)
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != OutboxSnapshotUnavailableCode {
		t.Fatalf("snapshot mismatch health code = %q", got)
	}
}

func TestOutboxRegistryCloseWaitsForInflightAndCanRetryTimeout(t *testing.T) {
	planner := &outboxPlannerStub{entered: make(chan struct{}), release: make(chan struct{})}
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	registration, err := registry.Register(planner)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := registry.EnsureBeforeAck(context.Background(), otelRuntimeEnvelope(5))
		done <- err
	}()
	<-planner.entered
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := registration.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close(timeout) = %v", err)
	}
	if _, err := registry.Register(&outboxPlannerStub{}); !errors.Is(err, ErrOutboxPlannerActive) {
		t.Fatalf("Register while closing = %v", err)
	}
	close(planner.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := registration.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register(&outboxPlannerStub{}); err != nil {
		t.Fatalf("Register after retried Close() = %v", err)
	}
}

func TestOutboxRegistryRejectsSecondActivePlanner(t *testing.T) {
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	if _, err := registry.Register(&outboxPlannerStub{}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register(&outboxPlannerStub{}); !errors.Is(err, ErrOutboxPlannerActive) {
		t.Fatalf("second Register() = %v", err)
	}
}

func TestOutboxRegistryConcurrentCloseRejectsNewEnsure(t *testing.T) {
	planner := &outboxPlannerStub{entered: make(chan struct{}), release: make(chan struct{})}
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	registration, err := registry.Register(planner)
	if err != nil {
		t.Fatal(err)
	}
	ensureDone := make(chan error, 1)
	go func() {
		_, ensureErr := registry.EnsureBeforeAck(context.Background(), otelRuntimeEnvelope(6))
		ensureDone <- ensureErr
	}()
	<-planner.entered
	closeResults := make(chan error, 2)
	closeStart := make(chan struct{})
	closeReady := make(chan struct{}, 2)
	closeContexts := []*closeObservedContext{newCloseObservedContext(), newCloseObservedContext()}
	for _, closeCtx := range closeContexts {
		go func(ctx context.Context) {
			closeReady <- struct{}{}
			<-closeStart
			closeResults <- registration.Close(ctx)
		}(closeCtx)
	}
	<-closeReady
	<-closeReady
	close(closeStart)
	for _, closeCtx := range closeContexts {
		<-closeCtx.observed
	}
	waitForRegistrationClosing(t, registry)
	select {
	case closeErr := <-closeResults:
		t.Fatalf("Close returned before in-flight Ensure: %v", closeErr)
	default:
	}
	ready, ensureErr := registry.EnsureBeforeAck(context.Background(), otelRuntimeEnvelope(7))
	if ready || !errors.Is(ensureErr, ErrOutboxPlannerUnavailable) || planner.callCount() != 1 {
		t.Fatalf("Ensure during Close() = %t, %v calls=%d", ready, ensureErr, planner.callCount())
	}
	close(planner.release)
	if err := <-ensureDone; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-closeResults; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := registry.Register(&outboxPlannerStub{}); err != nil {
		t.Fatalf("Register after concurrent Close() = %v", err)
	}
}

type closeObservedContext struct {
	observed chan struct{}
	never    chan struct{}
	once     sync.Once
}

func newCloseObservedContext() *closeObservedContext {
	return &closeObservedContext{observed: make(chan struct{}), never: make(chan struct{})}
}

func (*closeObservedContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (ctx *closeObservedContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.observed) })
	return ctx.never
}
func (*closeObservedContext) Err() error    { return nil }
func (*closeObservedContext) Value(any) any { return nil }

func waitForRegistrationClosing(t *testing.T, registry *OutboxRegistry) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		registry.mu.Lock()
		closing := registry.active != nil && registry.active.closing
		registry.mu.Unlock()
		if closing {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("registration did not enter closing state")
}

type outboxPlannerStub struct {
	mu               sync.Mutex
	calls            int
	err              error
	snapshotID       string
	entered, release chan struct{}
	enteredCloseOnce sync.Once
}

func (planner *outboxPlannerStub) SnapshotID() string {
	if planner.snapshotID != "" {
		return planner.snapshotID
	}
	return "snapshot-current"
}

func (planner *outboxPlannerStub) EnsureEnvelope(
	context.Context,
	realtime.CaptureEnvelope,
) (realtime.FanoutRecord, error) {
	planner.mu.Lock()
	planner.calls++
	planner.mu.Unlock()
	if planner.entered != nil {
		planner.enteredCloseOnce.Do(func() { close(planner.entered) })
		<-planner.release
	}
	return realtime.FanoutRecord{FanoutID: "fanout-safe"}, planner.err
}

func (planner *outboxPlannerStub) callCount() int {
	planner.mu.Lock()
	defer planner.mu.Unlock()
	return planner.calls
}

type outboxDiagnosticStub struct {
	mu       sync.Mutex
	events   []otel.FanoutDiagnostic
	failures int
	err      error
}

func (sink *outboxDiagnosticStub) RecordFanoutDiagnostic(_ context.Context, event otel.FanoutDiagnostic) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.events = append(sink.events, event)
	if sink.failures > 0 {
		sink.failures--
		return sink.err
	}
	return nil
}

func otelRuntimeEnvelope(sequence uint64) realtime.CaptureEnvelope {
	envelope := runtimeEnvelope(sequence)
	envelope.EnvelopeID = "otel-envelope"
	envelope.Source = "otel"
	envelope.Kind = "otel_log"
	return envelope
}
