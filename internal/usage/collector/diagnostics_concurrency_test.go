package collector

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
)

type concurrentDiagnosticsCollector struct {
	calls       atomic.Int32
	mu          sync.Mutex
	diagnostics []DiscoveryDiagnostic
}

type blockingDiagnosticsCollector struct {
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
}

func (*blockingDiagnosticsCollector) ID() string { return "blocking" }
func (source *blockingDiagnosticsCollector) Discover(context.Context, usage.Settings) ([]Candidate, error) {
	source.enteredOnce.Do(func() { close(source.entered) })
	<-source.release
	return nil, nil
}
func (*blockingDiagnosticsCollector) Scan(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	panic("no candidates")
}

func (source *concurrentDiagnosticsCollector) ID() string { return "concurrent" }

func (source *concurrentDiagnosticsCollector) Discover(context.Context, usage.Settings) ([]Candidate, error) {
	call := source.calls.Add(1)
	source.mu.Lock()
	source.diagnostics = []DiscoveryDiagnostic{{Err: fmt.Errorf("diagnostic-%d", call)}}
	source.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	return nil, nil
}

func (source *concurrentDiagnosticsCollector) TakeDiscoveryDiagnostics() []DiscoveryDiagnostic {
	source.mu.Lock()
	defer source.mu.Unlock()
	diagnostics := source.diagnostics
	source.diagnostics = nil
	return diagnostics
}

func (*concurrentDiagnosticsCollector) Scan(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	panic("no candidates")
}

func TestCoordinatorPairsDiagnosticsWithConcurrentDiscover(t *testing.T) {
	source := &concurrentDiagnosticsCollector{}
	coordinator := NewCoordinator(newRecordingStore(), source)
	start := make(chan struct{})
	reports := make(chan usage.CollectReport, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			result, err := coordinator.Run(context.Background(), usage.DefaultSettings())
			if err != nil {
				t.Errorf("run: %v", err)
				return
			}
			reports <- result[0]
		}()
	}
	close(start)
	wait.Wait()
	close(reports)
	seen := map[string]bool{}
	for report := range reports {
		if len(report.Warnings) != 1 {
			t.Fatalf("unpaired diagnostics: %#v", report.Warnings)
		}
		seen[report.Warnings[0]] = true
	}
	if len(seen) != 2 {
		t.Fatalf("diagnostics were mixed or lost: %#v", seen)
	}
}

func TestCoordinatorConcurrentRunWaitHonorsContext(t *testing.T) {
	source := &blockingDiagnosticsCollector{entered: make(chan struct{}), release: make(chan struct{})}
	coordinator := NewCoordinator(newRecordingStore(), source)
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_, _ = coordinator.Run(context.Background(), usage.DefaultSettings())
	}()
	<-source.entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	secondDone := make(chan error, 1)
	go func() {
		_, err := coordinator.Run(ctx, usage.DefaultSettings())
		secondDone <- err
	}()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("concurrent run error = %v", err)
		}
	case <-time.After(100 * time.Millisecond):
		close(source.release)
		<-firstDone
		t.Fatal("concurrent Run ignored context while waiting")
	}
	close(source.release)
	<-firstDone
}
