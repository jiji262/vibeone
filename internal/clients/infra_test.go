package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// setTempHome 把 HOME 指向临时目录,保证测试绝不触碰真实 ~/.claude、~/.vibeone。
func setTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	return home
}

// writeFileT 建目录并写文件的测试辅助。
func writeFileT(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

func TestPathsFollowHome(t *testing.T) {
	home := setTempHome(t)
	path, err := claudeSettingsPath()
	if err != nil {
		t.Fatalf("claudeSettingsPath: %v", err)
	}
	if path != filepath.Join(home, ".claude", "settings.json") {
		t.Fatalf("claude 路径 = %q", path)
	}
	authPath, err := codexAuthPath()
	if err != nil || authPath != filepath.Join(home, ".codex", "auth.json") {
		t.Fatalf("codex auth 路径 = %q err=%v", authPath, err)
	}
	// 数据根目录名由 internal/appdata 决定,这里不重复字面量,避免改名时两处不同步。
	wantPrefix := filepath.Join(appdata.RootDir(), "data", "usage", "clients")
	if !strings.HasPrefix(originalDirPath(), wantPrefix) || !strings.HasPrefix(backupsDirPath(), wantPrefix) {
		t.Fatalf("快照/备份目录未落在 %s: %q %q", wantPrefix, originalDirPath(), backupsDirPath())
	}
	if len(clientFiles(serverconfig.ClientCodex)) != 2 || len(clientFiles(serverconfig.ClientClaudeCode)) != 1 {
		t.Fatal("clientFiles 表内容不对")
	}
	if clientFiles("grok") != nil {
		t.Fatal("未知客户端应返回 nil")
	}
}

func TestClaudePathsHonorConfiguredDirectory(t *testing.T) {
	home := setTempHome(t)
	configured := filepath.Join(home, "claude-profile")
	t.Setenv("CLAUDE_CONFIG_DIR", configured)
	claudeSettings, codexConfig, err := OverlayConfigPaths()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(configured, "settings.json"); claudeSettings != want {
		t.Fatalf("Claude settings = %q, want %q", claudeSettings, want)
	}
	if want := filepath.Join(home, ".codex", "config.toml"); codexConfig != want {
		t.Fatalf("Codex config = %q, want %q", codexConfig, want)
	}
}

func TestAtomicWriteDoesNotTouchTargetOnFailure(t *testing.T) {
	home := setTempHome(t)
	// 目标是目录时 rename 必然失败,借此验证失败语义与临时文件清理。
	target := filepath.Join(home, "dir-target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := atomicWrite(target, []byte("x")); err == nil {
		t.Fatal("对目录写入应失败")
	}
	entries, _ := os.ReadDir(home)
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp.") {
			t.Fatalf("残留临时文件 %s", entry.Name())
		}
	}
}

func TestBackupFileBestEffort(t *testing.T) {
	home := setTempHome(t)
	source := filepath.Join(home, ".claude", "settings.json")
	writeFileT(t, source, `{"a":1}`)
	backupFile(source, "claude-settings")
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) != 1 {
		t.Fatalf("应产生 1 份备份: err=%v n=%d", err, len(entries))
	}
	name := entries[0].Name()
	if !strings.HasPrefix(name, "claude-settings-") || !strings.HasSuffix(name, ".bak") {
		t.Fatalf("备份名不合规: %q", name)
	}
	// 源文件不存在时不产生备份、不 panic
	backupFile(filepath.Join(home, "nope.json"), "claude-settings")
	entries, _ = os.ReadDir(backupsDirPath())
	if len(entries) != 1 {
		t.Fatal("不存在的源不应产生备份")
	}
}

func TestLiveIsManaged(t *testing.T) {
	setTempHome(t)
	if liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("无文件不应判定为接管")
	}
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_AUTH_TOKEN":"vibeone-relay"}}`)
	if !liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("占位 key 应判定为接管")
	}
	writeFileT(t, path, `not json`)
	if liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("非法 JSON 宽松读取应返回未接管")
	}
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"vibeone-relay"}`)
	if !liveIsManaged(serverconfig.ClientCodex) {
		t.Fatal("codex 占位 key 应判定为接管")
	}
	if !isLocalhost("HTTP://127.0.0.1:18081/claude") || !isLocalhost("http://[::1]:9/x") || isLocalhost("https://relay.example") {
		t.Fatal("isLocalhost 判定不对")
	}
}
