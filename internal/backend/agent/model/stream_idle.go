package modeladapter

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	defaultProviderStreamIdleTimeout = 4 * time.Minute
	minProviderStreamIdleTimeout     = 30 * time.Second
)

type providerStreamIdleWatchdog struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	timeout time.Duration
	timer   *time.Timer

	mu       sync.Mutex
	body     io.Closer
	stopped  bool
	timedOut bool
	err      error
}

func newProviderStreamIdleWatchdog(parent context.Context, timeout time.Duration) (context.Context, *providerStreamIdleWatchdog) {
	if parent == nil {
		parent = context.Background()
	}
	timeout = normalizeProviderStreamIdleTimeoutDuration(timeout)
	ctx, cancel := context.WithCancelCause(parent)
	watchdog := &providerStreamIdleWatchdog{
		ctx:     ctx,
		cancel:  cancel,
		timeout: timeout,
		err:     providerStreamIdleTimeoutError(timeout),
	}
	watchdog.timer = time.AfterFunc(watchdog.timeout, watchdog.expire)
	return ctx, watchdog
}

func (watchdog *providerStreamIdleWatchdog) AttachBody(body io.Closer) {
	if watchdog == nil || body == nil {
		return
	}
	watchdog.mu.Lock()
	watchdog.body = body
	shouldClose := watchdog.timedOut || watchdog.stopped
	watchdog.mu.Unlock()
	if shouldClose {
		_ = body.Close()
	}
}

func (watchdog *providerStreamIdleWatchdog) MarkEffectiveContent() {
	if watchdog == nil {
		return
	}
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	if watchdog.stopped || watchdog.timedOut || watchdog.timer == nil {
		return
	}
	watchdog.timer.Reset(watchdog.timeout)
}

func (watchdog *providerStreamIdleWatchdog) Stop() {
	if watchdog == nil {
		return
	}
	watchdog.mu.Lock()
	if watchdog.stopped {
		watchdog.mu.Unlock()
		return
	}
	watchdog.stopped = true
	watchdog.body = nil
	if watchdog.timer != nil {
		watchdog.timer.Stop()
	}
	watchdog.mu.Unlock()
	watchdog.cancel(nil)
}

func (watchdog *providerStreamIdleWatchdog) Err() error {
	if watchdog == nil {
		return nil
	}
	watchdog.mu.Lock()
	defer watchdog.mu.Unlock()
	if watchdog.timedOut {
		return watchdog.err
	}
	return nil
}

func (watchdog *providerStreamIdleWatchdog) expire() {
	watchdog.mu.Lock()
	if watchdog.stopped || watchdog.timedOut {
		watchdog.mu.Unlock()
		return
	}
	watchdog.timedOut = true
	body := watchdog.body
	err := watchdog.err
	watchdog.mu.Unlock()

	watchdog.cancel(err)
	if body != nil {
		_ = body.Close()
	}
}

func normalizeProviderStreamIdleTimeoutDuration(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return defaultProviderStreamIdleTimeout
	}
	if timeout < minProviderStreamIdleTimeout {
		return minProviderStreamIdleTimeout
	}
	return timeout
}

// ProviderStreamIdleTimeoutError 是空闲看门狗的超时错误:文本与改造前一致,
// IdleTimeout() 供 reqdiag 按类型归类。
type ProviderStreamIdleTimeoutError struct {
	timeout time.Duration
}

// Error 返回与改造前相同的超时文本。
func (err *ProviderStreamIdleTimeoutError) Error() string {
	seconds := int(err.timeout / time.Second)
	if seconds > 0 && err.timeout == time.Duration(seconds)*time.Second {
		return fmt.Sprintf("provider stream idle timeout after %ds without effective content", seconds)
	}
	return fmt.Sprintf("provider stream idle timeout after %s without effective content", err.timeout)
}

// IdleTimeout 标明这是空闲超时。
func (err *ProviderStreamIdleTimeoutError) IdleTimeout() bool { return true }

func providerStreamIdleTimeoutError(timeout time.Duration) error {
	return &ProviderStreamIdleTimeoutError{timeout: timeout}
}

// ProviderStreamIdleWatchdog 是流空闲兜底的导出别名,供 relay 中继复用
// 与 Cursor 出口适配器完全相同的超时语义(spec §4.2)。
type ProviderStreamIdleWatchdog = providerStreamIdleWatchdog

// NewProviderStreamIdleWatchdog 是导出构造。与包内 newProviderStreamIdleWatchdog
// 的唯一差别是不做 30s 下限收紧:生产调用方传入 Manager.ProviderStreamIdleTimeout
// 的归一化结果(本就 ≥30s),而测试需要注入亚秒级超时来验证切断行为。
func NewProviderStreamIdleWatchdog(parent context.Context, timeout time.Duration) (context.Context, *ProviderStreamIdleWatchdog) {
	if parent == nil {
		parent = context.Background()
	}
	if timeout <= 0 {
		timeout = defaultProviderStreamIdleTimeout
	}
	ctx, cancel := context.WithCancelCause(parent)
	watchdog := &providerStreamIdleWatchdog{
		ctx:     ctx,
		cancel:  cancel,
		timeout: timeout,
		err:     providerStreamIdleTimeoutError(timeout),
	}
	watchdog.timer = time.AfterFunc(watchdog.timeout, watchdog.expire)
	return ctx, watchdog
}
