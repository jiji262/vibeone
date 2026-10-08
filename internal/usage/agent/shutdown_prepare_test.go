package agent

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

const shutdownOrderTimeout = time.Second

type shutdownOrder struct {
	mu    sync.Mutex
	steps []string
}

func (order *shutdownOrder) add(step string) {
	order.mu.Lock()
	defer order.mu.Unlock()
	order.steps = append(order.steps, step)
}

func (order *shutdownOrder) snapshot() []string {
	order.mu.Lock()
	defer order.mu.Unlock()
	return slices.Clone(order.steps)
}

type orderedScheduler struct {
	schedulerStub
	order *shutdownOrder
}

func (scheduler *orderedScheduler) Shutdown(context.Context) error {
	scheduler.order.add("scheduler")
	return nil
}

type preparingHook struct {
	hookStub
	order *shutdownOrder
}

func (hook *preparingHook) PrepareShutdown() { hook.order.add("prepare") }

func (hook *preparingHook) Shutdown(context.Context) error {
	hook.order.add("hook")
	return nil
}

// 后台工作(首次建桶)会占住全局写锁;它若到最后关库时才被叫停,停 scheduler 时
// 扫描结果的写入就排在它后面,白耗关停预算还丢结果。所以叫停必须排在最前面。
func TestShutdownPreparesHooksBeforeStoppingScheduler(t *testing.T) {
	order := &shutdownOrder{}
	runtime := &runningAgent{scheduler: &orderedScheduler{order: order},
		hooks: []LifecycleHook{&preparingHook{order: order}}}
	if err := runtime.shutdown(shutdownOrderTimeout); err != nil {
		t.Fatal(err)
	}
	if got, want := order.snapshot(), []string{"prepare", "scheduler", "hook"}; !slices.Equal(got, want) {
		t.Fatalf("关停顺序 = %v,期望 %v", got, want)
	}
}

// 启动中途失败的清理走同一条关停顺序。
func TestCleanupStartedPreparesHooksBeforeStoppingScheduler(t *testing.T) {
	order := &shutdownOrder{}
	runtime := &runningAgent{scheduler: &orderedScheduler{order: order},
		hooks: []LifecycleHook{&preparingHook{order: order}}}
	if err := cleanupStarted(runtime, shutdownOrderTimeout, true); err != nil {
		t.Fatal(err)
	}
	if got, want := order.snapshot(), []string{"prepare", "scheduler", "hook"}; !slices.Equal(got, want) {
		t.Fatalf("清理顺序 = %v,期望 %v", got, want)
	}
}
