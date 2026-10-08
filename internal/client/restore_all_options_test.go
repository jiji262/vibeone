package client

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	backend "cursor/internal/backend"
	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// degradedPollInterval 是等待降级态时的轮询间隔。
const degradedPollInterval = 50 * time.Millisecond

// 证书移除会弹系统授权框,只能由用户在清单里单独点;全部还原连证书探针都不能碰。
// 同时验证 Cursor 代理设置按值清理、登录缓存与 Claude 联动被还原。
func TestRestoreAllNeverRemovesCertificate(t *testing.T) {
	service, home := residueTestService(t)
	forbidCertificateOps(t, service)
	accountRestored := false
	trustOps.RestoreCursorAccount = func(*ProxyService) error { accountRestored = true; return nil }
	settingsPath := writeCursorUserSettings(t, home, `{"editor.fontSize":14,"http.proxy":"http://127.0.0.1:18080","http.proxySupport":"on"}`)
	targets, err := clientsengine.DefaultClaudeIntegrationTargets(appdata.UsageClientIntegrationStatePath())
	if err != nil {
		t.Fatal(err)
	}
	enabled := serverconfig.Config{Clients: map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: true, Integrations: serverconfig.ClientIntegrationsConfig{VSCodeExtension: true}},
	}}
	if err := clientsengine.SyncClaudeIntegrations(enabled, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatalf("sync integrations: %v", err)
	}

	footprint, err := runRestoreAll(t, service, RestoreAllOptions{})
	if err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, settingsPath, "{\n  \"editor.fontSize\": 14\n}\n")
	if !accountRestored {
		t.Fatal("全部还原应还原 Cursor 登录缓存")
	}
	if footprint.ClaudeVSCode || footprint.Pending {
		t.Fatalf("全部还原后联动与代理都应还原: %+v", footprint)
	}
}

// 卸载前清理:另外关掉全部接管开关与联动并保存,下次启动不会再接管。
func TestRestoreAllDisableBindingsTurnsOffSwitches(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := filepath.Join(home, ".claude", "settings.json")
	writeLiveFile(t, claudePath, takenOverOriginal)
	saved := saveEnabledClientConfig(t, service.store, serverconfig.ClientClaudeCode, func(cfg *serverconfig.Config) {
		binding := cfg.Clients[serverconfig.ClientClaudeCode]
		binding.Integrations = serverconfig.ClientIntegrationsConfig{VSCodeExtension: true, DesktopApp: true, SkipOnboarding: true}
		cfg.Clients[serverconfig.ClientClaudeCode] = binding
	})
	if err := clientsengine.Apply(serverconfig.ClientClaudeCode, saved.Clients[serverconfig.ClientClaudeCode], "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply takeover: %v", err)
	}

	if _, err := runRestoreAll(t, service, RestoreAllOptions{DisableBindings: true}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, claudePath, takenOverOriginal)
	cfg, err := service.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	binding := cfg.Clients[serverconfig.ClientClaudeCode]
	if binding.Enabled || binding.Integrations != (serverconfig.ClientIntegrationsConfig{}) {
		t.Fatalf("卸载前清理应关掉接管开关与联动, got %+v", binding)
	}
}

// 「全部还原」不带选项时不碰接管开关:下次启动仍按开关重新接管。
func TestRestoreAllKeepsSwitchesByDefault(t *testing.T) {
	service, home := residueTestService(t)
	takeOverClaude(t, service, home)
	before, err := os.ReadFile(service.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, service.configPath, string(before))
}

// usage composer 没注入(用量组件创建失败)时,客户端恢复一律失败,错误要说清原因与手工出路。
func TestRestoreAllExplainsMissingComposer(t *testing.T) {
	service, home := residueTestService(t)
	takeOverClaude(t, service, home)
	service.clientOverlayState = clientOverlayState{}

	_, err := runRestoreAll(t, service, RestoreAllOptions{})
	if err == nil {
		t.Fatal("composer 缺失时应报错")
	}
	for _, want := range []string{"用量统计组件", appdata.UsageClientOriginalRootPath()} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误应包含 %q, got %v", want, err)
		}
	}
}

// 用户自己配的 Cursor 代理(公司代理)不是我方写的,全部还原绝不能删(停服时按键清理的旧路径会删)。
func TestRestoreAllKeepsUserOwnCursorProxy(t *testing.T) {
	service, home := residueTestService(t)
	content := `{"http.proxy":"http://proxy.corp.example:8080","http.proxySupport":"on","cursor.general.disableHttp2":true}`
	settingsPath := writeCursorUserSettings(t, home, content)

	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	assertFileContent(t, settingsPath, content)
}

// 钉住旧行为:停止服务仍按键清理 Cursor 代理设置(那时键必然是本次会话刚写的),
// 不随全部还原改成按值清理——抽出 stopLocked 后 StopProxy 的步骤逐一不变。
func TestStopProxyStillClearsCursorProxyByKey(t *testing.T) {
	service, home := residueTestService(t)
	settingsPath := writeCursorUserSettings(t, home, `{"editor.fontSize":14,"http.proxy":"http://127.0.0.1:18080","http.proxySupport":"fallback"}`)

	if _, err := service.StopProxy(); err != nil {
		t.Fatalf("StopProxy: %v", err)
	}
	assertFileContent(t, settingsPath, "{\n  \"editor.fontSize\": 14\n}\n")
}

// 确认框在 macOS 上声明会清除 NODE_EXTRA_CA_CERTS(frontend/src/state/managedFootprint.js):
// 服务没在运行时全部还原也要清一次(崩溃后 launchctl 里还留着),其它平台不碰。
func TestRestoreAllClearsNodeExtraCACertsOnDarwinOnly(t *testing.T) {
	service, _ := residueTestService(t)
	takeNodeCACertCalls()
	if _, err := runRestoreAll(t, service, RestoreAllOptions{}); err != nil {
		t.Fatalf("RestoreAllManaged: %v", err)
	}
	want := "[]"
	if goruntime.GOOS == "darwin" {
		want = "[clear]"
	}
	if got := fmt.Sprint(takeNodeCACertCalls()); got != want {
		t.Fatalf("NODE_EXTRA_CA_CERTS 调用不符: got %s want %s", got, want)
	}
}

// 配置降级(config.yaml 写坏、热重载失败)时 LoadUserConfig 不报错,返回的是上次可用的配置。卸载前
// 清理不能拿它保存——会盖掉用户正在修的文件;客户端文件照样还原,开关留到配置修好后再关。
func TestUninstallCleanupKeepsUnloadableConfig(t *testing.T) {
	service, home := residueTestService(t)
	claudePath := takeOverClaude(t, service, home)
	host, err := backend.NewHost(service.store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	service.backendHost = host
	broken := "clients: [broken\n"
	if err := os.WriteFile(service.configPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	waitConfigDegraded(t, service)
	if cfg, err := service.LoadUserConfig(); err != nil || !cfg.Clients[serverconfig.ClientClaudeCode].Enabled {
		t.Fatalf("前提:降级态下应返回上次可用、开关仍开着的配置, err=%v", err)
	}

	_, err = runRestoreAll(t, service, RestoreAllOptions{DisableBindings: true})
	if err == nil || !strings.Contains(err.Error(), "接管开关没有关闭") {
		t.Fatalf("降级态下应说明开关没有关闭, got %v", err)
	}
	assertFileContent(t, service.configPath, broken)
	assertFileContent(t, claudePath, takenOverOriginal)
}

// waitConfigDegraded 反复读配置,直到热重载发现文件写坏、进入降级态。热重载有最小间隔
// (NewHost 刚读过一次),这里按状态轮询,不按固定时长等待。
func waitConfigDegraded(t *testing.T, service *ProxyService) {
	t.Helper()
	deadline := time.Now().Add(restoreAllTimeout)
	for time.Now().Before(deadline) {
		if _, err := service.LoadUserConfig(); err != nil {
			t.Fatalf("降级态下 LoadUserConfig 不应报错: %v", err)
		}
		if service.backendHost.ConfigHealth().Degraded {
			return
		}
		time.Sleep(degradedPollInterval)
	}
	t.Fatal("config.yaml 写坏后一直没有进入降级态")
}
