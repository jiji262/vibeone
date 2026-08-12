package client

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// freeListenAddr 打开一个临时监听器取得系统分配的空闲端口,随即关闭复用地址;
// 存在极小概率被其它进程抢占,属于本地端口类测试的常见权衡。
func freeListenAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

// TestStartProxyRollsBackBackendOnRelayStartFailure 复现 finding #7:relay 监听
// 地址被占用导致 start_relay 失败时,此前已成功启动的 backendHost 必须被回滚
// 停掉,不能留下一个 UI 无法感知、也无法通过任何按钮停止的半启动态监听器。
func TestStartProxyRollsBackBackendOnRelayStartFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	store := serverconfig.NewStore(configPath, dir)

	// 提前占用 relay 端口,模拟「被其它本机进程占用」的真实故障场景;
	// backend/proxy 端口各自取空闲端口,避免与占用端口的监听器冲突。
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy relay port: %v", err)
	}
	defer occupied.Close()

	cfg := serverconfig.DefaultConfig()
	cfg.BackendListenAddr = freeListenAddr(t)
	cfg.ProxyListenAddr = freeListenAddr(t)
	cfg.RelayListenAddr = occupied.Addr().String()
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
	}

	if _, err := service.StartProxy(); err == nil {
		t.Fatal("relay 端口被占用应导致启动失败")
	} else if !strings.Contains(err.Error(), "监听中继地址") && !strings.Contains(err.Error(), "relay") {
		t.Fatalf("错误应指向 relay 监听失败,得到: %v", err)
	}

	state := service.GetState()
	if state.BackendRunning {
		t.Fatal("start_relay 失败后应回滚已启动的 backendHost,但 BackendRunning 仍为 true")
	}
	if state.RelayRunning {
		t.Fatal("start_relay 失败后 RelayRunning 不应为 true")
	}
}
