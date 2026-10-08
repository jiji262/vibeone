package backend

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// 快速 quit→relaunch 时旧实例可能晚至 shutdown 尾声才释放 18090。
// Start 必须在端口被占时带退避重试等待释放,而不是立刻 EADDRINUSE 失败
// 让新实例「打不开」;等待期间 ctx 取消(应用退出)要立即放弃。

// newListenTestHost 建 host,测试结束(含 t.Fatal)时一定 Stop:NewHost 就会起后台
// history 维护,不 Stop 就没人等它退出。
func newListenTestHost(t *testing.T, listenAddr string) *Host {
	t.Helper()
	dir := t.TempDir()
	store := serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir)
	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = listenAddr
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	host, err := NewHost(store, nil)
	if err != nil {
		t.Fatalf("new host: %v", err)
	}
	t.Cleanup(func() { stopWithin(t, host, 3*time.Second) })
	return host
}

func occupiedAddr(t *testing.T) (string, net.Listener) {
	t.Helper()
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	return blocker.Addr().String(), blocker
}

func TestStartWaitsForOccupiedPortToRelease(t *testing.T) {
	addr, blocker := occupiedAddr(t)
	host := newListenTestHost(t, addr)
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = blocker.Close()
	}()
	if err := host.Start(context.Background()); err != nil {
		t.Fatalf("Start 应等到端口释放后成功: %v", err)
	}
	defer func() { _ = host.Stop(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := host.HealthCheck(ctx); err != nil {
		t.Fatalf("重试成功后健康检查应通过: %v", err)
	}
}

// 时间敏感断言直接打在 listenWithRetry 上:host.Start 前置的 rebuild
// 在负载高的机器上本身要跑十几秒,会污染对重试逻辑的计时判断。
func TestListenWithRetryAbortsOnContextCancel(t *testing.T) {
	addr, blocker := occupiedAddr(t)
	defer func() { _ = blocker.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	listener, err := listenWithRetry(ctx, addr)
	if err == nil {
		_ = listener.Close()
		t.Fatal("端口被占且 ctx 取消时应失败")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("ctx 取消后应立即放弃,实际等了 %s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("错误应携带取消原因: %v", err)
	}
}

func TestListenWithRetryFailsFastOnPermanentError(t *testing.T) {
	started := time.Now()
	listener, err := listenWithRetry(context.Background(), "127.0.0.1:99999")
	if err == nil {
		_ = listener.Close()
		t.Fatal("非法监听地址应立即失败")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("永久性错误不应进入重试等待,实际等了 %s", elapsed)
	}
}

func TestStartRecordsListenFailureInLastRunError(t *testing.T) {
	addr, blocker := occupiedAddr(t)
	defer func() { _ = blocker.Close() }()
	host := newListenTestHost(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := host.Start(ctx)
	if err == nil {
		_ = host.Stop(context.Background())
		t.Fatal("端口被占且 ctx 已取消时 Start 应失败")
	}
	if !strings.Contains(err.Error(), "监听内置后端") {
		t.Fatalf("错误应说明监听失败: %v", err)
	}
	if host.LastRunError() == nil {
		t.Fatal("监听失败应记录到 LastRunError 供健康检查透出")
	}
}
