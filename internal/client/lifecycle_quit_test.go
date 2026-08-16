package client

import (
	"strings"
	"testing"
	"time"
)

// 复现启动/退出竞态(2026-08-16 真机事故):ShutdownForQuit 不与 StartProxy 串行,
// 退出钩子在启动中途插入执行,teardown 关掉刚绑定的 listener,启动侧健康检查
// 报出误导性的「进程内成功但 loopback 拒连」。退出必须:先置 quitting、
// 取消在途启动,再拿 lifecycleMu 串行执行 teardown。

func TestStartProxyRefusedAfterShutdownForQuit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath, dir, store := newTestClientStore(t)
	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	service.ShutdownForQuit()

	_, err := service.StartProxy()
	if err == nil {
		t.Fatal("退出后 StartProxy 应拒绝启动")
	}
	if !strings.Contains(err.Error(), "退出") {
		t.Fatalf("错误应说明应用正在退出,得到: %v", err)
	}
}

func TestShutdownForQuitCancelsInflightStartThenWaitsForLifecycleMu(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath, dir, store := newTestClientStore(t)
	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	// 模拟在途启动:持有 lifecycleMu 并注册取消回调(StartProxy 的真实行为)。
	canceled := make(chan struct{})
	service.lifecycleMu.Lock()
	service.registerStartCancel(func() { close(canceled) })

	done := make(chan struct{})
	go func() {
		service.ShutdownForQuit()
		close(done)
	}()

	// 取消必须发生在拿锁之前:在途启动收到取消信号才会尽快释放 lifecycleMu。
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("ShutdownForQuit 未取消在途启动")
	}
	// teardown 必须还在等锁:启动没退出前不能开始拆资源。
	select {
	case <-done:
		t.Fatal("teardown 未等待在途启动释放 lifecycleMu")
	case <-time.After(100 * time.Millisecond):
	}

	service.clearStartCancel()
	service.lifecycleMu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("释放 lifecycleMu 后 teardown 未完成")
	}
}
