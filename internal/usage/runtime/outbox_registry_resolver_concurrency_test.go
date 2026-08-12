package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestOutboxRegistrySingleflightsConcurrentSnapshotResolution(t *testing.T) {
	resolver := newBlockingSnapshotResolver()
	registry := NewOutboxRegistry(OutboxRegistryConfig{Resolver: resolver})
	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	for index := 0; index < workers; index++ {
		go func(sequence uint64) {
			<-start
			ready, err := registry.EnsureBeforeAck(
				context.Background(), snapshotEnvelope(sequence, "snapshot-shared"),
			)
			if err == nil && !ready {
				err = errors.New("snapshot was not ready")
			}
			results <- err
		}(uint64(100 + index))
	}
	close(start)
	<-resolver.entered
	waitForRegistryUseCount(t, registry, workers)
	if calls := resolver.resolveCount(); calls != 1 {
		t.Fatalf("concurrent Resolve calls = %d", calls)
	}
	close(resolver.unblock)
	for index := 0; index < workers; index++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if releases := resolver.releaseCount(); releases != 1 {
		t.Fatalf("snapshot release calls = %d", releases)
	}
}

func TestOutboxRegistryCloseTimesOutDuringReleaseAndCanRetry(t *testing.T) {
	registry := NewOutboxRegistry(OutboxRegistryConfig{})
	releaseStarted, releaseUnblock := make(chan struct{}), make(chan struct{})
	if _, err := registry.Register(newResolverPlanner("snapshot-current"), func() {
		close(releaseStarted)
		<-releaseUnblock
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- registry.Close(ctx) }()
	<-releaseStarted
	<-ctx.Done()
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Close(blocked release) = %v", err)
		}
	case <-time.After(100 * time.Millisecond):
		close(releaseUnblock)
		t.Fatalf("Close ignored deadline during release: %v", <-result)
	}
	close(releaseUnblock)
	if err := registry.Close(context.Background()); err != nil {
		t.Fatalf("Close(retry) = %v", err)
	}
}

type blockingSnapshotResolver struct {
	mu           sync.Mutex
	enteredOnce  sync.Once
	entered      chan struct{}
	unblock      chan struct{}
	resolveCalls int
	releases     int
}

func newBlockingSnapshotResolver() *blockingSnapshotResolver {
	return &blockingSnapshotResolver{entered: make(chan struct{}), unblock: make(chan struct{})}
}

func (resolver *blockingSnapshotResolver) Resolve(
	_ context.Context,
	id string,
) (SnapshotPlanner, SnapshotRelease, error) {
	resolver.mu.Lock()
	resolver.resolveCalls++
	resolver.mu.Unlock()
	resolver.enteredOnce.Do(func() { close(resolver.entered) })
	<-resolver.unblock
	return newResolverPlanner(id), func() {
		resolver.mu.Lock()
		resolver.releases++
		resolver.mu.Unlock()
	}, nil
}

func (resolver *blockingSnapshotResolver) resolveCount() int {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	return resolver.resolveCalls
}

func (resolver *blockingSnapshotResolver) releaseCount() int {
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	return resolver.releases
}

func waitForRegistryUseCount(t *testing.T, registry *OutboxRegistry, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		registry.mu.Lock()
		got := registry.useCount
		registry.mu.Unlock()
		if got == want {
			time.Sleep(10 * time.Millisecond)
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("registry use count did not reach %d", want)
}
