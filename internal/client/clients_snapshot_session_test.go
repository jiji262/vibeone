package client

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
	"cursor/internal/usage/overlay"
)

// failingFinishOverlay 执行回调后报错,模拟 overlay 收尾失败。与真实实现(overlay.Manager.rollbackExternal)
// 一样把 live 回滚到回调之前:受管配置由它自己写回,sidecar 交给 rollback 回调。不回滚的话 live 已恢复、
// 条目还在,条目就成了陈旧条目,后续停服只归档不恢复,测不到「收尾失败要报错」。
type failingFinishOverlay struct {
	livePath string
}

func (double failingFinishOverlay) ComposeExternal(_ overlay.Source, operation, rollback func() error) error {
	before, err := os.ReadFile(double.livePath)
	if err != nil {
		return err
	}
	if err := operation(); err != nil {
		return err
	}
	if err := os.WriteFile(double.livePath, before, 0o600); err != nil {
		return err
	}
	return errors.Join(errors.New("overlay finish failed"), rollback())
}

// composeProbeOverlay 记录回调是否正在执行,供 Forget 时机断言。
type composeProbeOverlay struct{ inCompose bool }

func (probe *composeProbeOverlay) ComposeExternal(_ overlay.Source, operation, _ func() error) error {
	probe.inCompose = true
	defer func() { probe.inCompose = false }()
	return operation()
}

func newSessionTestService(t *testing.T, composer UsageOverlayComposer) (*ProxyService, string, *serverconfig.Store) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	settings := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, settings, `{"env":{"FOO":"bar"}}`)
	configPath, dir, store := newTestClientStore(t)
	saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	service := &ProxyService{configPath: configPath, logsRoot: dir, store: store,
		clientTakeoverLocks: newClientTakeoverLocks()}
	AttachUsageOverlay(composer)(service)
	return service, settings, store
}

func snapshotCapturedT(t *testing.T, clientID string) bool {
	t.Helper()
	captured, _, err := clientsengine.SnapshotInfo(clientID)
	if err != nil {
		t.Fatal(err)
	}
	return captured
}

func TestSnapshotForgottenAfterSuccessfulRestore(t *testing.T) {
	service, _, store := newSessionTestService(t, passthroughClientOverlay{})
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if !snapshotCapturedT(t, serverconfig.ClientClaudeCode) {
		t.Fatal("接管后应有本次会话快照")
	}
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if snapshotCapturedT(t, serverconfig.ClientClaudeCode) {
		t.Fatal("停用接管成功后快照应丢弃")
	}
	// 停服路径(restoreCapturedClients)同样在恢复成功后丢弃
	cfg := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	if err := service.applyEnabledClients(cfg); err != nil {
		t.Fatal(err)
	}
	if err := service.restoreCapturedClients(cfg, restoreCauseStop); err != nil {
		t.Fatal(err)
	}
	if snapshotCapturedT(t, serverconfig.ClientClaudeCode) {
		t.Fatal("停服恢复成功后快照应丢弃")
	}
}

func TestSnapshotKeptWhenOverlayFinishFails(t *testing.T) {
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	AttachUsageOverlay(failingFinishOverlay{livePath: settings})(service)
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err == nil {
		t.Fatal("overlay 收尾失败应报错")
	}
	if !snapshotCapturedT(t, serverconfig.ClientClaudeCode) {
		t.Fatal("收尾失败时 live 会被回滚,快照必须保留")
	}
	cfg := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	if err := service.restoreCapturedClients(cfg, restoreCauseStop); err == nil {
		t.Fatal("停服路径收尾失败也应报错")
	}
	if !snapshotCapturedT(t, serverconfig.ClientClaudeCode) {
		t.Fatal("停服路径收尾失败时快照必须保留")
	}
}

// TestForgetRunsUnderClientLockAfterCompose 钉住 Forget 的时机:compose 整体成功之后、
// 释放客户端锁之前。放进回调会在收尾失败时丢快照;放到锁外会被并发 Apply 抢在前面。
func TestForgetRunsUnderClientLockAfterCompose(t *testing.T) {
	probe := &composeProbeOverlay{}
	service, _, _ := newSessionTestService(t, probe)
	if _, err := service.ApplyClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	calls := 0
	original := forgetClientSnapshot
	t.Cleanup(func() { forgetClientSnapshot = original })
	forgetClientSnapshot = func(clientID string) error {
		calls++
		if probe.inCompose {
			t.Error("Forget 不能在 ComposeExternal 回调里执行")
		}
		service.clientTakeoverLocks.mu.Lock()
		lock := service.clientTakeoverLocks.locks[clientID]
		service.clientTakeoverLocks.mu.Unlock()
		if lock.TryLock() {
			lock.Unlock()
			t.Error("Forget 必须在持有客户端接管锁时执行")
		}
		return original(clientID)
	}
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("Forget 调用次数 = %d, want 1", calls)
	}
}

func TestRestoreClientTakeoverNoEntryUnmanagedIsNoop(t *testing.T) {
	recorder := &recordingClientOverlay{}
	service, settings, _ := newSessionTestService(t, recorder)
	before, _ := os.ReadFile(settings)
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("停服后再点停用接管不应报「尚未保存原始快照」: %v", err)
	}
	if len(recorder.sources) != 0 {
		t.Fatalf("无事可做时不应进入 overlay 事务: %v", recorder.sources)
	}
	assertFileEqual(t, settings, before)
}

func TestRestoreClientTakeoverNoEntryStillDisablesBinding(t *testing.T) {
	service, _, store := newSessionTestService(t, passthroughClientOverlay{})
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	cfg, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Clients[serverconfig.ClientClaudeCode].Enabled {
		t.Fatal("no-op 路径也必须把 Enabled=false 落盘,否则下次启动会重新接管")
	}
}

func TestRestoreClientTakeoverNoEntryStripsClaudeResidue(t *testing.T) {
	service, settings, _ := newSessionTestService(t, passthroughClientOverlay{})
	writeLiveFile(t, settings, `{"env":{"FOO":"bar","ANTHROPIC_AUTH_TOKEN":"vibeone-relay","ANTHROPIC_MODEL":"vibeone-sonnet"},"hooks":{}}`)
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(settings)
	if strings.Contains(string(data), "vibeone-") || !strings.Contains(string(data), "FOO") || !strings.Contains(string(data), "hooks") {
		t.Fatalf("无快照时应只剥我方值: %s", data)
	}
}

// TestStopThenDisableKeepsUserLoopbackBaseURL 钉住旧行为:用户原本就把 BASE_URL 指向自己的
// 本机服务(回环 /claude,自建中转一类)。接管→停服(快照已丢弃)→再点停用接管,
// settings.json 必须逐字节等于原文。
func TestStopThenDisableKeepsUserLoopbackBaseURL(t *testing.T) {
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	original := []byte(`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3000/claude","ANTHROPIC_AUTH_TOKEN":"cr_user"}}`)
	writeLiveFile(t, settings, string(original))
	cfg := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	if err := service.applyEnabledClients(cfg); err != nil {
		t.Fatal(err)
	}
	if err := service.restoreCapturedClients(cfg, restoreCauseStop); err != nil {
		t.Fatal(err)
	}
	assertFileEqual(t, settings, original)
	if _, err := service.RestoreClientTakeover(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	assertFileEqual(t, settings, original)
}

// TestRestoreClientTakeoverNoEntryUserLoopbackIsNoop:没有快照条目、live 只有用户自己的回环
// 地址(没有占位 key、没有 vibeone- 别名)时,停用接管是 no-op,不进 overlay 事务、文件不变。
func TestRestoreClientTakeoverNoEntryUserLoopbackIsNoop(t *testing.T) {
	recorder := &recordingClientOverlay{}
	service, settings, store := newSessionTestService(t, recorder)
	claudeLive := []byte(`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3000/claude","ANTHROPIC_AUTH_TOKEN":"cr_user"}}`)
	writeLiveFile(t, settings, string(claudeLive))
	home := filepath.Dir(filepath.Dir(settings))
	codexConfig := filepath.Join(home, ".codex", "config.toml")
	codexLive := []byte("[model_providers.local]\nname = \"local\"\nbase_url = \"http://127.0.0.1:8080/codex/v1\"\n")
	writeLiveFile(t, codexConfig, string(codexLive))
	saveEnabledClientConfig(t, store, serverconfig.ClientCodex, nil)
	for _, clientID := range []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex} {
		if _, err := service.RestoreClientTakeover(clientID); err != nil {
			t.Fatalf("%s 无证据时停用接管应为 no-op: %v", clientID, err)
		}
	}
	if len(recorder.sources) != 0 {
		t.Fatalf("无事可做时不应进入 overlay 事务: %v", recorder.sources)
	}
	assertFileEqual(t, settings, claudeLive)
	assertFileEqual(t, codexConfig, codexLive)
}

// TestStopRestoreToleratesConcurrentDisable:停服路径在锁外预检到快照后、拿到客户端锁之前,
// 并发的「停用接管」已恢复并丢弃了快照。停服路径拿到锁后不能再报「尚未保存原始快照」。
func TestStopRestoreToleratesConcurrentDisable(t *testing.T) {
	service, settings, store := newSessionTestService(t, passthroughClientOverlay{})
	original, _ := os.ReadFile(settings)
	cfg := saveEnabledClientConfig(t, store, serverconfig.ClientClaudeCode, nil)
	if err := service.applyEnabledClients(cfg); err != nil {
		t.Fatal(err)
	}
	realInfo := clientSnapshotInfo
	t.Cleanup(func() { clientSnapshotInfo = realInfo })
	raced := false
	clientSnapshotInfo = func(clientID string) (bool, int64, error) {
		captured, at, err := realInfo(clientID)
		if !raced {
			// 预检返回之后、停服路径拿锁之前,并发的停用接管跑完(它自己拿锁、恢复、丢弃快照)。
			raced = true
			if _, raceErr := service.RestoreClientTakeover(clientID); raceErr != nil {
				t.Fatalf("并发停用接管失败: %v", raceErr)
			}
		}
		return captured, at, err
	}
	if err := service.restoreCapturedClients(cfg, restoreCauseStop); err != nil {
		t.Fatalf("快照已被并发恢复并丢弃时,停服路径应视为已恢复: %v", err)
	}
	assertFileEqual(t, settings, original)
}
