package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// TestStopProxyContinuesShutdownWhenClientRestoreFails 复现待办 A1 的核心场景:
// 客户端恢复失败(config.toml 恢复目标路径被占用)时,StopProxy 不能提前返回卡在
// 「MITM 已停、relay 未停、Cursor 设置未清」的半停机态——relay/backend 必须继续被
// 停止,错误聚合进 lastError 并从返回值透出。
func TestStopProxyContinuesShutdownWhenClientRestoreFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	authPath := filepath.Join(home, ".codex", "auth.json")
	codexConfigLivePath := filepath.Join(home, ".codex", "config.toml")
	writeLiveFile(t, authPath, `{"OPENAI_API_KEY":"real-key","tokens":{"id_token":"x"}}`)
	writeLiveFile(t, codexConfigLivePath, "wire_api = \"chat\"\n")

	configPath, dir, store := newTestClientStore(t)
	saved := saveEnabledClientConfig(t, store, serverconfig.ClientCodex, func(cfg *serverconfig.Config) {
		cfg.BackendListenAddr = freeListenAddr(t)
		cfg.RelayListenAddr = freeListenAddr(t)
	})
	binding := saved.Clients[serverconfig.ClientCodex]
	if err := clientsengine.Apply(serverconfig.ClientCodex, binding, "http://"+saved.RelayListenAddr); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}

	// 模拟 config.toml 恢复目标路径被占用(权限问题/路径冲突等真实故障),
	// 制造「auth.json 能恢复、config.toml 不能恢复」的部分失败场景。
	if err := os.Remove(codexConfigLivePath); err != nil {
		t.Fatalf("remove config.toml: %v", err)
	}
	if err := os.MkdirAll(codexConfigLivePath, 0o755); err != nil {
		t.Fatalf("mkdir config.toml: %v", err)
	}

	backendHost, relayHost := newRunningBackendAndRelay(t, store)

	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		backendHost:         backendHost,
		relayHost:           relayHost,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}
	service.cursorSettingsApplied = true

	state, stopErr := service.StopProxy()
	if stopErr == nil {
		t.Fatal("客户端恢复失败应通过返回值透出错误")
	}
	if !strings.Contains(stopErr.Error(), "客户端配置恢复失败") {
		t.Fatalf("错误信息应指出客户端恢复失败: %v", stopErr)
	}
	if state.LastError == "" || !strings.Contains(state.LastError, "客户端配置恢复失败") {
		t.Fatalf("恢复失败应聚合进 LastError,得到 %q", state.LastError)
	}
	if state.BackendRunning {
		t.Fatal("客户端恢复失败不应阻断 backend 停止")
	}
	if state.RelayRunning {
		t.Fatal("客户端恢复失败不应阻断 relay 停止")
	}
	if state.CursorSettingsApplied {
		t.Fatal("客户端恢复失败不应阻断 ClearCursorSettings 执行")
	}
	if backendHost.IsRunning() || relayHost.IsRunning() {
		t.Fatal("backend/relay 实际未被停止")
	}
	// auth.json 应回滚到「本次 Restore 调用开始时」的字节(接管态占位 key),
	// 而不是放任其停在半写状态。
	authData, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatalf("读取 auth.json 失败: %v", err)
	}
	if !strings.Contains(string(authData), serverconfig.RelayPlaceholderKey) {
		t.Fatalf("config.toml 恢复失败时 auth.json 应回滚到调用前字节,得到 %q", authData)
	}
}

// TestShutdownForQuitAggregatesRestoreFailureWithoutBlockingShutdown 验证退出路径:
// 退出前尽力恢复被接管客户端,恢复失败用 errors.Join 聚合进 lastError,
// 但不阻断 relay/backend 的实际停止。
func TestShutdownForQuitAggregatesRestoreFailureWithoutBlockingShutdown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	authPath := filepath.Join(home, ".codex", "auth.json")
	codexConfigLivePath := filepath.Join(home, ".codex", "config.toml")
	writeLiveFile(t, authPath, `{"OPENAI_API_KEY":"real-key"}`)
	writeLiveFile(t, codexConfigLivePath, "wire_api = \"chat\"\n")

	_, dir, store := newTestClientStore(t)
	saved := saveEnabledClientConfig(t, store, serverconfig.ClientCodex, func(cfg *serverconfig.Config) {
		cfg.BackendListenAddr = freeListenAddr(t)
		cfg.RelayListenAddr = freeListenAddr(t)
	})
	binding := saved.Clients[serverconfig.ClientCodex]
	if err := clientsengine.Apply(serverconfig.ClientCodex, binding, "http://"+saved.RelayListenAddr); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}

	if err := os.Remove(codexConfigLivePath); err != nil {
		t.Fatalf("remove config.toml: %v", err)
	}
	if err := os.MkdirAll(codexConfigLivePath, 0o755); err != nil {
		t.Fatalf("mkdir config.toml: %v", err)
	}

	backendHost, relayHost := newRunningBackendAndRelay(t, store)

	service := &ProxyService{
		logsRoot:            dir,
		store:               store,
		backendHost:         backendHost,
		relayHost:           relayHost,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	service.ShutdownForQuit()

	state := service.GetState()
	if state.LastError == "" || !strings.Contains(state.LastError, "恢复 codex 失败") {
		t.Fatalf("退出时的恢复失败应通过 errors.Join 聚合进 LastError,得到 %q", state.LastError)
	}
	if backendHost.IsRunning() {
		t.Fatal("恢复失败不应阻断退出流程中的 backend 停止")
	}
	if relayHost.IsRunning() {
		t.Fatal("恢复失败不应阻断退出流程中的 relay 停止")
	}
}
