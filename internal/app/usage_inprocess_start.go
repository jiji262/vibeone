package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"cursor/internal/usage/agent"
)

// inProcessUsageRuntime owns the usage runtime that used to live in a separate
// launchd process. Opening a multi-gigabyte SQLite database and replaying
// migrations takes long enough to freeze app startup, so the build runs in the
// background and every RPC waits for readiness instead.
type inProcessUsageRuntime struct {
	// start 可注入：测试必须能替换掉它,否则会打开真实的用量数据库。
	start   func(context.Context) (*agent.InProcess, error)
	ready   chan struct{}
	once    sync.Once
	mu      sync.Mutex
	runtime *agent.InProcess
	err     error
}

func newInProcessUsageRuntime(start func(context.Context) (*agent.InProcess, error)) *inProcessUsageRuntime {
	if start == nil {
		start = startInProcessUsageRuntime
	}
	return &inProcessUsageRuntime{start: start, ready: make(chan struct{})}
}

// Start builds and starts the runtime in the background. It returns immediately.
func (holder *inProcessUsageRuntime) Start(ctx context.Context) {
	if holder == nil || holder.start == nil {
		return
	}
	go func() {
		runtime, err := holder.start(ctx)
		holder.mu.Lock()
		holder.runtime, holder.err = runtime, err
		holder.mu.Unlock()
		holder.once.Do(func() { close(holder.ready) })
	}()
}

// Await blocks until the runtime is serving, the build failed, or ctx ends.
func (holder *inProcessUsageRuntime) Await(ctx context.Context) (*agent.InProcess, error) {
	if holder == nil {
		return nil, fmt.Errorf("usage runtime is not configured")
	}
	select {
	case <-holder.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	holder.mu.Lock()
	defer holder.mu.Unlock()
	if holder.err != nil {
		return nil, holder.err
	}
	if holder.runtime == nil {
		return nil, fmt.Errorf("usage runtime is unavailable")
	}
	return holder.runtime, nil
}

func (holder *inProcessUsageRuntime) Shutdown() error {
	if holder == nil {
		return nil
	}
	holder.mu.Lock()
	runtime := holder.runtime
	holder.mu.Unlock()
	if runtime == nil {
		return nil
	}
	return runtime.Shutdown()
}

// retireBackgroundAgent removes a LaunchAgent/Task registration left by an older
// build. Without it the previous background process would keep the leader lock
// and write the same database as the in-process runtime.
func retireBackgroundAgent(ctx context.Context, cleanup *agent.Cleanup) error {
	if cleanup == nil {
		return nil
	}
	if err := cleanup.Uninstall(ctx); err != nil {
		return errors.Join(fmt.Errorf("retire background usage agent"), err)
	}
	return nil
}
