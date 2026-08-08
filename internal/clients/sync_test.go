package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func syncFixture(t *testing.T) ClaudeIntegrationTargets {
	t.Helper()
	dir := t.TempDir()
	desktop := ClaudeDesktopPaths{
		NormalConfig: filepath.Join(dir, "Claude", "claude_desktop_config.json"),
		ThreePConfig: filepath.Join(dir, "Claude-3p", "claude_desktop_config.json"),
		ProfileDir:   filepath.Join(dir, "Claude-3p", "configLibrary"),
	}
	if err := os.MkdirAll(filepath.Dir(desktop.NormalConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	return ClaudeIntegrationTargets{
		VSCodeConfigPath: filepath.Join(dir, "dot-claude", "config.json"),
		OnboardingPath:   filepath.Join(dir, ".claude.json"),
		Desktop:          desktop,
		DesktopPresent:   true,
		BackupDir:        filepath.Join(dir, "backups"),
		StatePath:        filepath.Join(dir, "integration_state.json"),
	}
}

func syncConfig(enabled bool, integrations serverconfig.ClientIntegrationsConfig) serverconfig.Config {
	return serverconfig.Config{Clients: map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: enabled, Integrations: integrations},
	}}
}

func TestSyncAppliesAllSwitches(t *testing.T) {
	targets := syncFixture(t)
	cfg := syncConfig(true, serverconfig.ClientIntegrationsConfig{
		VSCodeExtension: true, DesktopApp: true, SkipOnboarding: true,
	})
	if err := SyncClaudeIntegrations(cfg, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"] != "any" {
		t.Fatal("VS Code 标记未写入")
	}
	if readTestJSON(t, targets.OnboardingPath)["hasCompletedOnboarding"] != true {
		t.Fatal("引导标记未写入")
	}
	profile := readTestJSON(t, targets.Desktop.profilePath())
	if profile["inferenceGatewayBaseUrl"] != "http://127.0.0.1:18081/claude" ||
		profile["inferenceGatewayApiKey"] != serverconfig.RelayPlaceholderKey {
		t.Fatalf("桌面 profile 应指向中继 /claude 且用占位 key: %#v", profile)
	}
}

func TestSyncRestoresWhenRelayStopped(t *testing.T) {
	targets := syncFixture(t)
	cfg := syncConfig(true, serverconfig.ClientIntegrationsConfig{
		VSCodeExtension: true, DesktopApp: true, SkipOnboarding: true,
	})
	if err := SyncClaudeIntegrations(cfg, targets, "http://127.0.0.1:18081", true); err != nil {
		t.Fatal(err)
	}
	// 中继停止:接管失效,VS Code 标记应摘除、桌面应恢复官方;引导标记保留。
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync stopped: %v", err)
	}
	if _, exists := readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"]; exists {
		t.Fatal("中继停止后 VS Code 标记应摘除")
	}
	if fileExists(targets.Desktop.profilePath()) {
		t.Fatal("中继停止后桌面 profile 应删除")
	}
	if readTestJSON(t, targets.Desktop.ThreePConfig)["deploymentMode"] != "1p" {
		t.Fatal("桌面应退回 1p")
	}
	if readTestJSON(t, targets.OnboardingPath)["hasCompletedOnboarding"] != true {
		t.Fatal("引导标记与接管解耦,不应被删除")
	}
}

func TestSyncNeverTouchesUnmanagedDesktop(t *testing.T) {
	targets := syncFixture(t)
	// 开关全关且从未接管:不得对桌面 App 做任何写入(包括"恢复")。
	cfg := syncConfig(false, serverconfig.ClientIntegrationsConfig{})
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if fileExists(targets.Desktop.ThreePConfig) || fileExists(targets.Desktop.metaPath()) {
		t.Fatal("从未接管的桌面 App 配置不得被创建/改写")
	}
	if fileExists(targets.VSCodeConfigPath) || fileExists(targets.OnboardingPath) {
		t.Fatal("全关状态不得凭空建任何文件")
	}
	// 外部工具用户场景:config.json 已有同值标记 "any",但我方从未接管
	// (无接管记录)。启动/停止/保存配置触发的全关同步绝不能删它。
	if err := os.MkdirAll(filepath.Dir(targets.VSCodeConfigPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targets.VSCodeConfigPath, []byte(`{"primaryApiKey":"any"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SyncClaudeIntegrations(cfg, targets, "", false); err != nil {
		t.Fatalf("sync with foreign marker: %v", err)
	}
	if readTestJSON(t, targets.VSCodeConfigPath)["primaryApiKey"] != "any" {
		t.Fatal("他方工具写入的标记不得被全关同步删除")
	}
}
