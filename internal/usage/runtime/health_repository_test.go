package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
	usageService "cursor/internal/usage/service"
)

func TestHealthRepositoryProjectsRuntimeStateWithoutDiagnosticPaths(t *testing.T) {
	backend := &healthStoreStub{health: usage.Health{
		Agent:   usage.AgentHealth{ID: "agent", LastError: "open /private/runtime"},
		Sources: []usage.SourceHealth{{LastError: "read C:\\private\\source", Action: "inspect /private/source"}},
		Gaps:    []usage.DataGap{{Reason: "read /private/raw.json", Action: "retry /private/raw.json"}},
	}}
	runtimeHealth := NewRuntimeHealth()
	runtimeHealth.setFailure("capture_replay_failed")
	repository, err := NewHealthRepository(backend, runtimeHealth)
	if err != nil {
		t.Fatal(err)
	}
	health, err := repository.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.Agent.LastError != "capture_replay_failed" || !health.Agent.Recoverable {
		t.Fatalf("runtime health was not projected: %#v", health.Agent)
	}
	if health.Sources[0].LastError != "usage source error" || health.Gaps[0].Reason != "usage data gap" ||
		strings.Contains(strings.Join([]string{health.Sources[0].Action, health.Gaps[0].Action}, " "), "/private") {
		t.Fatalf("health leaked local paths: %#v", health)
	}
}

func TestHealthRepositoryDoesNotLeakRuntimeProducerPath(t *testing.T) {
	backend := &healthStoreStub{health: usage.Health{
		Sources: []usage.SourceHealth{{ProducerID: "/private/source"}},
		Gaps:    []usage.DataGap{{ProducerID: "C:\\private\\gap"}},
	}}
	runtimeHealth := NewRuntimeHealth()
	runtimeHealth.recordCapture(realtime.CaptureEnvelope{ProducerID: "/private/producer", Sequence: 1})
	repository, err := NewHealthRepository(backend, runtimeHealth)
	if err != nil {
		t.Fatal(err)
	}
	health, err := repository.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if health.Agent.ProducerID != "" || health.Sources[0].ProducerID != "" || health.Gaps[0].ProducerID != "" {
		t.Fatalf("producer path leaked through health: %#v", health)
	}
}

func TestHealthDecoratedRepositoryUsesRuntimeProjection(t *testing.T) {
	backend := &healthServiceStub{health: usage.Health{Agent: usage.AgentHealth{LastError: "open /private/runtime"}}}
	runtimeHealth := NewRuntimeHealth()
	runtimeHealth.setFailure("capture_replay_failed")
	repository, err := NewHealthDecoratedRepository(backend, runtimeHealth)
	if err != nil {
		t.Fatal(err)
	}
	health, err := repository.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if backend.calls != 1 || health.Agent.LastError != "capture_replay_failed" {
		t.Fatalf("GetHealth() calls=%d health=%#v", backend.calls, health.Agent)
	}
}

func TestHealthRepositoryRejectsMissingDependenciesAndCanceledCalls(t *testing.T) {
	if repository, err := NewHealthRepository(nil, NewRuntimeHealth()); err == nil || repository != nil {
		t.Fatalf("NewHealthRepository(nil, health) = %#v, %v", repository, err)
	}
	if repository, err := NewHealthRepository(&healthStoreStub{}, nil); err == nil || repository != nil {
		t.Fatalf("NewHealthRepository(store, nil) = %#v, %v", repository, err)
	}
	backend := &healthStoreStub{}
	repository, _ := NewHealthRepository(backend, NewRuntimeHealth())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repository.GetHealth(ctx); !errors.Is(err, context.Canceled) || backend.calls != 0 {
		t.Fatalf("GetHealth() error=%v calls=%d", err, backend.calls)
	}
}

type healthStoreStub struct {
	health usage.Health
	err    error
	calls  int
}

func (stub *healthStoreStub) GetHealth(context.Context) (usage.Health, error) {
	stub.calls++
	return stub.health, stub.err
}

// healthServiceStub embeds the remaining service repository methods because the decorator only replaces GetHealth.
type healthServiceStub struct {
	usageService.Repository
	health usage.Health
	calls  int
}

func (stub *healthServiceStub) GetHealth(context.Context) (usage.Health, error) {
	stub.calls++
	return stub.health, nil
}
