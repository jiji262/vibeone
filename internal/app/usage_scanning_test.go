package app

import (
	"context"
	"sync/atomic"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
)

// scanningScheduler 只报告有没有在扫,不真的扫。
type scanningScheduler struct{ scanning atomic.Bool }

func (*scanningScheduler) Start(context.Context) (agent.ScanSubmission, error) {
	return agent.ScanSubmission{}, nil
}
func (*scanningScheduler) Shutdown(context.Context) error { return nil }
func (scheduler *scanningScheduler) Scanning() bool       { return scheduler.scanning.Load() }

type healthOnlyService struct{ agent.Service }

func (healthOnlyService) GetHealth(context.Context) (usage.Health, error) {
	return usage.Health{ID: "local"}, nil
}

type noEvents struct{}

func (noEvents) ListUsageEvents(context.Context, int64, int) ([]agent.PersistedEvent, error) {
	return nil, nil
}

// 界面靠这一项知道第一次扫描完没完;库里没有它,要由运行时补上。
func TestUsageHealthSaysWhetherAScanIsRunning(t *testing.T) {
	useShortUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	paths, err := agent.DefaultIPCPaths()
	if err != nil {
		t.Fatal(err)
	}
	scheduler := &scanningScheduler{}
	holder := newInProcessUsageRuntime(func(ctx context.Context) (*agent.InProcess, error) {
		process, err := agent.NewInProcess(agent.RunnerConfig{Paths: paths, Service: healthOnlyService{}, Events: noEvents{}, Scheduler: scheduler})
		if err != nil {
			return nil, err
		}
		return process, process.Start(ctx)
	})
	holder.Start(context.Background())
	t.Cleanup(func() { _ = holder.Shutdown(context.Background()) })
	client := desktopUsageHealthClient{UsageAgentClient: newInProcessUsageClient(holder)}
	for _, scanning := range []bool{true, false} {
		scheduler.scanning.Store(scanning)
		if health, err := client.GetHealth(context.Background()); err != nil || health.ID != "local" || health.Scanning != scanning {
			t.Fatalf("健康状态 = %+v, %v, 想要 scanning=%v", health, err, scanning)
		}
	}
}
