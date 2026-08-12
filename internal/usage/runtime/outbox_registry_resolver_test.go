package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

func TestOutboxRegistryResolvesMismatchedSnapshotOnceAndCachesIt(t *testing.T) {
	resolver := newSnapshotResolverStub()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver})
	current := newResolverPlanner("snapshot-current")
	if _, err := registry.Register(current); err != nil {
		t.Fatal(err)
	}
	envelope := snapshotEnvelope(31, "snapshot-history")
	for range 2 {
		ready, err := registry.EnsureBeforeAck(context.Background(), envelope)
		if err != nil || !ready {
			t.Fatalf("EnsureBeforeAck(history) = %t, %v", ready, err)
		}
	}
	if resolver.resolveCount("snapshot-history") != 1 || current.callCount() != 0 {
		t.Fatalf("resolve/current calls = %d/%d", resolver.resolveCount("snapshot-history"), current.callCount())
	}
	if err := registry.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resolver.releaseCount("snapshot-history") != 1 {
		t.Fatalf("historical release calls = %d", resolver.releaseCount("snapshot-history"))
	}
}

func TestOutboxRegistrySnapshotResolverFailureStaysPendingAndSafe(t *testing.T) {
	secret := "https://secret.example Authorization PAYLOAD"
	resolver := newSnapshotResolverStub()
	resolver.err = errors.New(secret)
	health := NewRuntimeHealth()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver, Health: health})
	ready, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(32, "snapshot-missing"))
	if ready || !errors.Is(err, ErrOutboxSnapshotUnavailable) || containsUnsafeDetail(err.Error()) {
		t.Fatalf("EnsureBeforeAck(missing snapshot) = %t, %v", ready, err)
	}
	if got := health.Project(usage.AgentHealth{}).LastError; got != OutboxSnapshotUnavailableCode {
		t.Fatalf("snapshot resolver health = %q", got)
	}
}

func TestOutboxRegistryRejectsResolverPlannerWithWrongSnapshotID(t *testing.T) {
	resolver := newSnapshotResolverStub()
	requested := "snapshot-requested"
	wrong := newResolverPlanner("snapshot-wrong")
	resolver.planners[requested] = wrong
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver})
	ready, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(35, requested))
	if ready || !errors.Is(err, ErrOutboxSnapshotUnavailable) {
		t.Fatalf("EnsureBeforeAck(wrong snapshot) = %t, %v", ready, err)
	}
	if wrong.callCount() != 0 || resolver.releaseCount(requested) != 1 {
		t.Fatalf("wrong planner calls/release = %d/%d", wrong.callCount(), resolver.releaseCount(requested))
	}
}

func TestOutboxRegistryCloseWaitsForResolvedPlannerAndCanRetry(t *testing.T) {
	resolver := newSnapshotResolverStub()
	planner := newResolverPlanner("snapshot-blocked")
	planner.entered, planner.release = make(chan struct{}), make(chan struct{})
	resolver.planners[planner.id] = planner
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver})
	ensureDone := make(chan error, 1)
	go func() {
		_, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(33, planner.id))
		ensureDone <- err
	}()
	<-planner.entered
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := registry.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close(timeout) = %v", err)
	}
	ready, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(34, planner.id))
	if ready || !errors.Is(err, ErrOutboxRegistryClosed) {
		t.Fatalf("EnsureBeforeAck(closing) = %t, %v", ready, err)
	}
	close(planner.release)
	if err := <-ensureDone; err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if resolver.releaseCount(planner.id) != 1 {
		t.Fatalf("resolved planner release calls = %d", resolver.releaseCount(planner.id))
	}
}

func TestOutboxRegistrationRemainsActiveUntilReleaseCompletes(t *testing.T) {
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	releaseStarted, releaseDone := make(chan struct{}), make(chan struct{})
	registration, err := registry.Register(newResolverPlanner("snapshot-current"), func() {
		close(releaseStarted)
		<-releaseDone
	})
	if err != nil {
		t.Fatal(err)
	}
	closeResult := make(chan error, 1)
	go func() { closeResult <- registration.Close(context.Background()) }()
	<-releaseStarted
	if _, err := registry.Register(newResolverPlanner("snapshot-next")); !errors.Is(err, ErrOutboxPlannerActive) {
		t.Fatalf("Register during release = %v", err)
	}
	close(releaseDone)
	if err := <-closeResult; err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register(newResolverPlanner("snapshot-next")); err != nil {
		t.Fatalf("Register after release = %v", err)
	}
}

func TestOutboxRegistryBoundsSnapshotCacheAndReloadsEvictedEntry(t *testing.T) {
	resolver := newSnapshotResolverStub()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver})
	for index := range OutboxSnapshotCacheLimit + 1 {
		id := fmt.Sprintf("snapshot-%02d", index)
		ready, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(uint64(40+index), id))
		if err != nil || !ready {
			t.Fatalf("EnsureBeforeAck(%s) = %t, %v", id, ready, err)
		}
	}
	if got := registry.cachedSnapshotCount(); got != OutboxSnapshotCacheLimit {
		t.Fatalf("snapshot cache size = %d", got)
	}
	first := "snapshot-00"
	if resolver.releaseCount(first) != 1 {
		t.Fatalf("evicted release calls = %d", resolver.releaseCount(first))
	}
	if _, err := registry.EnsureBeforeAck(context.Background(), snapshotEnvelope(99, first)); err != nil {
		t.Fatal(err)
	}
	if resolver.resolveCount(first) != 2 {
		t.Fatalf("evicted snapshot resolve calls = %d", resolver.resolveCount(first))
	}
	if err := registry.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type resolverPlannerStub struct {
	mu               sync.Mutex
	id               string
	calls            int
	entered, release chan struct{}
	enteredOnce      sync.Once
}

func newResolverPlanner(id string) *resolverPlannerStub { return &resolverPlannerStub{id: id} }
func (planner *resolverPlannerStub) SnapshotID() string { return planner.id }
func (planner *resolverPlannerStub) EnsureEnvelope(
	context.Context,
	realtime.CaptureEnvelope,
) (realtime.FanoutRecord, error) {
	planner.mu.Lock()
	planner.calls++
	planner.mu.Unlock()
	if planner.entered != nil {
		planner.enteredOnce.Do(func() { close(planner.entered) })
		<-planner.release
	}
	return realtime.FanoutRecord{FanoutID: "fanout-" + planner.id}, nil
}
func (planner *resolverPlannerStub) callCount() int {
	planner.mu.Lock()
	defer planner.mu.Unlock()
	return planner.calls
}

type snapshotResolverStub struct {
	mu       sync.Mutex
	planners map[string]*resolverPlannerStub
	resolved map[string]int
	released map[string]int
	err      error
}

func newSnapshotResolverStub() *snapshotResolverStub {
	return &snapshotResolverStub{planners: make(map[string]*resolverPlannerStub),
		resolved: make(map[string]int), released: make(map[string]int)}
}
func (resolver *snapshotResolverStub) Resolve(_ context.Context, id string) (SnapshotPlanner, SnapshotRelease, error) {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	resolver.resolved[id]++
	if resolver.err != nil {
		return nil, nil, resolver.err
	}
	planner := resolver.planners[id]
	if planner == nil {
		planner = newResolverPlanner(id)
		resolver.planners[id] = planner
	}
	return planner, func() {
		resolver.mu.Lock()
		resolver.released[id]++
		resolver.mu.Unlock()
	}, nil
}
func (resolver *snapshotResolverStub) resolveCount(id string) int {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	return resolver.resolved[id]
}
func (resolver *snapshotResolverStub) releaseCount(id string) int {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	return resolver.released[id]
}

func snapshotEnvelope(sequence uint64, snapshotID string) realtime.CaptureEnvelope {
	envelope := otelRuntimeEnvelope(sequence)
	envelope.Attributes = map[string]string{otel.FanoutSnapshotAttribute: snapshotID}
	return envelope
}

func containsUnsafeDetail(value string) bool {
	for _, unsafe := range []string{"secret.example", "Authorization", "PAYLOAD"} {
		if strings.Contains(value, unsafe) {
			return true
		}
	}
	return false
}
