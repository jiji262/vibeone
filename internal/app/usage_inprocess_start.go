package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"cursor/internal/logger"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/store"
)

// inProcessUsageRuntime owns the usage runtime that used to live in a separate
// launchd process. Converting an old database and opening the ledger can take
// long enough to freeze app startup, so the build runs in the background and
// every RPC waits for readiness instead.
type inProcessUsageRuntime struct {
	// start 可注入：测试必须能替换掉它,否则会打开真实的用量数据库。
	start func(context.Context) (*agent.InProcess, error)
	ready chan struct{}
	once  sync.Once
	mu    sync.Mutex
	// cancel 取消在途启动。启动 ctx 必须自己一份而不是直接用调用方的桌面级 ctx:
	// 退出时要能单独掐掉它,再等它退出。
	cancel  context.CancelFunc
	started bool
	// converts 表示这次启动要先转换旧库:到就绪之前都算转换中,发布账本后建汇总的那几秒也在内。
	converts bool
	runtime  *agent.InProcess
	err      error
}

func newInProcessUsageRuntime(start func(context.Context) (*agent.InProcess, error)) *inProcessUsageRuntime {
	if start == nil {
		start = startInProcessUsageRuntime
	}
	return &inProcessUsageRuntime{start: start, ready: make(chan struct{})}
}

// Start builds and starts the runtime in the background. It returns immediately.
//
// 三条日志(请求 / 就绪 / 失败)是这条路径唯一的可诊断性来源：失败时桥接层只会
// 把原因换成一句「不可用」,用户面板空白却拿不出任何可回传的线索。
func (holder *inProcessUsageRuntime) Start(ctx context.Context) {
	if holder == nil || holder.start == nil {
		return
	}
	holder.mu.Lock()
	if holder.started {
		holder.mu.Unlock()
		return
	}
	startCtx, cancel := context.WithCancel(ctx)
	pending, err := store.LegacyConversionPending()
	holder.started, holder.cancel, holder.converts = true, cancel, err == nil && pending
	holder.mu.Unlock()

	logger.Infof("usage runtime start requested")
	go func() {
		begin := time.Now()
		runtime, err := holder.start(startCtx)
		holder.mu.Lock()
		holder.runtime, holder.err = runtime, err
		holder.mu.Unlock()
		elapsed := time.Since(begin).Round(time.Millisecond)
		if err != nil {
			logger.Errorf("usage runtime start failed elapsed=%s err=%v", elapsed, err)
		} else {
			logger.Infof("usage runtime ready elapsed=%s", elapsed)
		}
		holder.once.Do(func() { close(holder.ready) })
	}()
}

// Await blocks until the runtime is serving, the build failed, or ctx ends.
func (holder *inProcessUsageRuntime) Await(ctx context.Context) (*agent.InProcess, error) {
	if holder == nil {
		return nil, fmt.Errorf("usage runtime is not configured")
	}
	if holder.converting() {
		return nil, agent.ErrConverting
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

// converting 报告启动是否正停在旧库转换上。转换比一次调用的预算还长,调用方要立即知道,不能等到超时。
func (holder *inProcessUsageRuntime) converting() bool {
	select {
	case <-holder.ready:
		return false
	default:
		holder.mu.Lock()
		defer holder.mu.Unlock()
		return holder.converts
	}
}

// Shutdown 先取消在途启动,再有界等它退出,最后关闭已就绪的运行时。
//
// 不等 = 进程可能在「打开数据库」的中途退出：转换旧库要几十秒,
// 半路被砍会留下需要下次启动收拾的残局。等待上界由调用方 ctx 给,
// 超时只记进返回值,绝不把退出流程卡死。
func (holder *inProcessUsageRuntime) Shutdown(ctx context.Context) error {
	if holder == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	holder.mu.Lock()
	cancel, started := holder.cancel, holder.started
	holder.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var waitErr error
	if started {
		select {
		case <-holder.ready:
		case <-ctx.Done():
			waitErr = fmt.Errorf("等待用量运行时启动结束超时: %w", ctx.Err())
			logger.Errorf("usage runtime shutdown gave up waiting for start err=%v", waitErr)
		}
	}
	holder.mu.Lock()
	runtime := holder.runtime
	holder.mu.Unlock()
	if runtime == nil {
		return waitErr
	}
	return errors.Join(waitErr, runtime.Shutdown())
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
