package app

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/usage/agent"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

// 关停一开始,持有数据库的 hook 就要叫停 store 的后台工作(首次建桶等),
// 但不能关库:之后停 scheduler 时扫描结果还要写进去。
func TestUsageAgentPreparesShutdownByCancellingStoreBackgroundWork(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var runnerConfig agent.RunnerConfig
	var database *store.Store
	deps := productionUsageAgentDependencies()
	deps.openStore = func(ctx context.Context, path string) (*store.Store, error) {
		opened, err := store.Open(ctx, path)
		database = opened
		return opened, err
	}
	deps.newOTelFactory = func(usageAgentOTelFactoryInput) (usageruntime.OTelRuntimeFactory, error) {
		return degradedUsageAgentOTelFactory(), nil
	}
	deps.newRunner = func(config agent.RunnerConfig) (usageAgentProcess, error) {
		runnerConfig = config
		return usageAgentProcessFunc(func(context.Context) error { return nil }), nil
	}
	process, err := buildUsageAgent(context.Background(), deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = process.Run(context.Background()) })
	preparers := 0
	for _, hook := range runnerConfig.Hooks {
		if preparer, ok := hook.(agent.ShutdownPreparer); ok {
			preparer.PrepareShutdown()
			preparers++
		}
	}
	if preparers == 0 {
		t.Fatal("没有任何 hook 在关停开始时叫停 store 的后台工作")
	}
	if err := database.WarmBucketCache(context.Background(), "UTC"); !errors.Is(err, context.Canceled) {
		t.Fatalf("叫停后再建桶返回 %v,期望 context.Canceled", err)
	}
	if _, err := database.GetHealth(context.Background()); err != nil {
		t.Fatalf("关停准备阶段不应关库: %v", err)
	}
}
