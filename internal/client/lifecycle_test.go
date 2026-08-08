package client

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	backend "cursor/internal/backend"
	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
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
	if err := backendHost.Start(); err != nil {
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

// TestStopProxyDegradesWhenSnapshotManifestCorrupt 验证 manifest 损坏时的降级行为:
// 拒绝对该客户端做任何恢复写入(防止覆盖/误删),错误经由返回值与 LastError 透出,
// 停机流程本身仍需完整跑完,不能卡死。
func TestStopProxyDegradesWhenSnapshotManifestCorrupt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, `{"env":{"FOO":"bar"}}`)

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

	manifestPath := filepath.Join(appdata.RootDir(), "clients", "original", "manifest.json")
	writeLiveFile(t, manifestPath, `{corrupt`)

	service := &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		clientTakeoverLocks: newClientTakeoverLocks(),
	}

	state, err := service.StopProxy()
	if err == nil {
		t.Fatal("manifest 损坏时应返回错误")
	}
	if !strings.Contains(err.Error(), "快照清单") || !strings.Contains(err.Error(), "已损坏") {
		t.Fatalf("错误信息应指出快照清单损坏: %v", err)
	}
	if state.LastError == "" {
		t.Fatal("manifest 损坏应留下 LastError")
	}
	// 保护性拒绝:manifest 损坏时不应做任何恢复写入,live 文件必须原样不变。
	current, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("读取 live 文件失败: %v", err)
	}
	if string(current) != string(takenOver) {
		t.Fatalf("manifest 损坏时不应改动 live 文件,期望 %q 得到 %q", takenOver, current)
	}
}
