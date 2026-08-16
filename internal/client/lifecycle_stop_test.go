package client

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	backend "cursor/internal/backend"
	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// --- 以下为 StopProxy / ShutdownForQuit 的客户端恢复路径测试 ---
// 这两条路径会改写用户真实的 ~/.claude、~/.codex 配置,必须用 t.TempDir +
// t.Setenv("HOME", ...) 隔离,绝不允许触碰真实 HOME。

// writeLiveFile 建目录并写文件,构造隔离 HOME 下的客户端 live 配置。
func writeLiveFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

// newTestClientStore 在与 HOME 无关的临时目录下创建独立的配置 store,
// 与被接管的 ~/.claude、~/.codex 完全分离。
func newTestClientStore(t *testing.T) (string, string, *serverconfig.Store) {
	t.Helper()
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	return configPath, dir, serverconfig.NewStore(configPath, dir)
}

// testProviderForClient 构造一个能通过归一化校验、类型与 clientID 匹配的 Provider。
func testProviderForClient(t *testing.T, clientID string) serverconfig.ProviderConfig {
	t.Helper()
	fixture := serverconfig.ProviderConfig{
		DisplayName: "测试渠道-" + clientID,
		Type:        serverconfig.ClientProviderType(clientID),
		BaseURL:     "https://api.example.com",
		APIKey:      "sk-test",
		Models: []serverconfig.ProviderModelConfig{
			{ModelID: "test-model", Enabled: true},
		},
	}
	normalized, err := serverconfig.NormalizeProviderConfigs([]serverconfig.ProviderConfig{fixture})
	if err != nil {
		t.Fatalf("normalize provider fixture: %v", err)
	}
	return normalized[0]
}

// saveEnabledClientConfig 保存一份「clientID 已启用接管、绑定有效 Provider」的配置。
func saveEnabledClientConfig(t *testing.T, store *serverconfig.Store, clientID string, mutate func(*serverconfig.Config)) serverconfig.Config {
	t.Helper()
	provider := testProviderForClient(t, clientID)
	cfg := serverconfig.DefaultConfig()
	cfg.Providers = []serverconfig.ProviderConfig{provider}
	cfg.Clients = map[string]serverconfig.ClientBindingConfig{
		clientID: {Enabled: true, PrimaryProviderID: provider.ID},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	saved, err := store.Save(context.Background(), cfg)
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	return saved
}

// newRunningBackendAndRelay 直接构造并启动 backend/relay(不经 ProxyService.StartProxy,
// 避免触发 ApplyCursorSettings 对真实 Cursor 配置/macOS 钥匙串的写入),
// 用于验证「客户端恢复失败不阻断服务停止」时 backend/relay 是否真的被停掉。
func newRunningBackendAndRelay(t *testing.T, store *serverconfig.Store) (*backend.Host, *relay.Host) {
	t.Helper()
	backendHost, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	if err := backendHost.Start(context.Background()); err != nil {
		t.Fatalf("start backend host: %v", err)
	}
	relayHost, err := relay.NewHost(backendHost.ConfigManager())
	if err != nil {
		t.Fatalf("new relay host: %v", err)
	}
	if err := relayHost.Start(); err != nil {
		t.Fatalf("start relay host: %v", err)
	}
	return backendHost, relayHost
}

// TestStopProxyRestoresCapturedClientSnapshot 验证 StopProxy 正常路径:
// 已接管的客户端配置在停机时被恢复回原始快照的逐字节内容。
func TestStopProxyRestoresCapturedClientSnapshot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	claudePath := filepath.Join(home, ".claude", "settings.json")
	original := `{"env":{"FOO":"bar"}}`
	writeLiveFile(t, claudePath, original)

	configPath, dir, store := newTestClientStore(t)
	saved := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	binding := saved.Clients[serverconfig.ClientClaudeCode]
	if err := clientsengine.Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}
	takenOver, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("读取接管后的 live 文件失败: %v", err)
	}
	if string(takenOver) == original {
		t.Fatal("接管未生效,live 文件仍是原始内容,测试前提不成立")
	}

	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
		clientOverlayState:  testClientOverlayState(),
	}

	state, err := service.StopProxy()
	if err != nil {
		t.Fatalf("StopProxy: %v", err)
	}
	if state.LastError != "" {
		t.Fatalf("正常恢复不应留下 LastError,得到 %q", state.LastError)
	}
	restored, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("读取恢复后的 claude 配置失败: %v", err)
	}
	if string(restored) != original {
		t.Fatalf("恢复内容不等于原始快照: 期望 %q 得到 %q", original, restored)
	}
}
