package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage/agent"
)

// 退出时若不等在途启动,进程会在「打开数据库」中途被砍：大库上迁移 / VACUUM
// 要几十秒,半路退出留下的残局要靠下次启动收拾。Shutdown 必须先取消再等它退出。
func TestUsageRuntimeShutdownCancelsAndWaitsForInflightStart(t *testing.T) {
	var finished atomic.Bool
	started := make(chan struct{})
	holder := newInProcessUsageRuntime(func(ctx context.Context) (*agent.InProcess, error) {
		close(started)
		<-ctx.Done() // 只有被取消才会返回，未取消则 Shutdown 必然超时
		time.Sleep(20 * time.Millisecond)
		finished.Store(true)
		return nil, ctx.Err()
	})

	holder.Start(context.Background())
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := holder.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if !finished.Load() {
		t.Fatal("Shutdown 在启动仍在跑时就返回了")
	}
}

// 启动卡死时不能把退出流程一起卡死：等待上界由调用方 ctx 给,超时冒泡进返回值。
func TestUsageRuntimeShutdownGivesUpWaitingWhenStartIgnoresCancel(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	started := make(chan struct{})
	holder := newInProcessUsageRuntime(func(context.Context) (*agent.InProcess, error) {
		close(started)
		<-release
		return nil, errors.New("永不返回的启动")
	})

	holder.Start(context.Background())
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := holder.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待超时必须冒泡，得到 %v", err)
	}
}

// 从未启动过就 Shutdown 不能挂在一个永远不会关闭的 ready 上。
func TestUsageRuntimeShutdownWithoutStartReturnsImmediately(t *testing.T) {
	holder := newInProcessUsageRuntime(func(context.Context) (*agent.InProcess, error) {
		t.Fatal("未调用 Start 时不应启动运行时")
		return nil, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := holder.Shutdown(ctx); err != nil {
		t.Fatalf("未启动时 Shutdown 应为 no-op，得到 %v", err)
	}
}

// 启动失败的原因必须能被 Await 的调用方拿到——桥接层据此把病因写进健康态。
func TestUsageRuntimeAwaitSurfacesStartFailureCause(t *testing.T) {
	cause := errors.New("open usage store: database disk image is malformed")
	holder := newInProcessUsageRuntime(func(context.Context) (*agent.InProcess, error) {
		return nil, cause
	})
	holder.Start(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := holder.Await(ctx); !errors.Is(err, cause) {
		t.Fatalf("Await 丢掉了启动失败原因，得到 %v", err)
	}
}

// 客户端把启动失败包成 UnavailableError 时必须保留 Cause——
// 桥接层正是靠 errors.As 取出它写进健康态的 LastError。
func TestInProcessUsageClientWrapsStartFailureWithCause(t *testing.T) {
	cause := errors.New("open usage store: database disk image is malformed")
	holder := newInProcessUsageRuntime(func(context.Context) (*agent.InProcess, error) {
		return nil, cause
	})
	holder.Start(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, _, err := newInProcessUsageClient(holder).await(ctx)
	var unavailable *agent.UnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("必须是 UnavailableError，得到 %T/%v", err, err)
	}
	if !errors.Is(unavailable.Cause, cause) {
		t.Fatalf("Cause 丢失，得到 %v", unavailable.Cause)
	}
}
