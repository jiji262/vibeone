package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func snapshotBytesT(t *testing.T, name string) string {
	t.Helper()
	return mustReadT(t, filepath.Join(originalDirPath(), name))
}

// archivedSnapshotsT 返回备份目录里归档快照的内容(按文件名过滤前缀)。
func archivedSnapshotsT(t *testing.T, snapshotName string) []string {
	t.Helper()
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil {
		return nil
	}
	var contents []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), snapshotArchivePrefix+snapshotName+"-") {
			contents = append(contents, mustReadT(t, filepath.Join(backupsDirPath(), entry.Name())))
		}
	}
	return contents
}

func applyCodexForTest(t *testing.T) {
	t.Helper()
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	if err := Apply(serverconfig.ClientCodex, binding, restoreTestRelay); err != nil {
		t.Fatalf("apply codex: %v", err)
	}
}

func TestForgetSnapshotRemovesEntryAndFilesOnly(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"tokens":{"access_token":"a"}}`)
	applyCodexForTest(t)
	applyClaudeForTest(t)
	if err := ForgetSnapshot(serverconfig.ClientCodex); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientCodex); captured {
		t.Fatal("Forget 后 codex 条目应消失")
	}
	if _, err := os.Stat(filepath.Join(originalDirPath(), "codex-auth.json")); !os.IsNotExist(err) {
		t.Fatalf("Forget 后快照文件应删除: %v", err)
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); !captured {
		t.Fatal("Forget 不能动其它客户端的条目")
	}
	if err := ForgetSnapshot(serverconfig.ClientCodex); err != nil {
		t.Fatalf("无条目时 Forget 应幂等: %v", err)
	}
}

func TestSnapshotRecapturedEachSession(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"v1"}}`)
	applyClaudeForTest(t)
	restoreClaudeForTest(t)
	if err := ForgetSnapshot(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	// 两次接管之间用户改了配置:下一会话的快照必须是改后的版本
	second := `{"env":{"FOO":"v2"},"hooks":{}}`
	writeFileT(t, path, second)
	applyClaudeForTest(t)
	if got := snapshotBytesT(t, "claude-settings.json"); got != second {
		t.Fatalf("新会话快照应是本次接管前的版本: %q", got)
	}
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if got := mustReadT(t, path); got != second {
		t.Fatalf("恢复应回到本次接管前,而不是首次接管前: %q", got)
	}
}

func TestCodexAuthSnapshotRefreshedEachSession(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"tokens":{"refresh_token":"old"}}`)
	applyCodexForTest(t)
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if err := ForgetSnapshot(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	// 两次接管之间 codex login 轮换了 token
	fresh := `{"tokens":{"refresh_token":"new"}}`
	writeFileT(t, authPath, fresh)
	applyCodexForTest(t)
	if got := snapshotBytesT(t, "codex-auth.json"); got != fresh {
		t.Fatalf("auth 快照应是本次接管前的最新登录态: %q", got)
	}
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if got := mustReadT(t, authPath); got != fresh {
		t.Fatalf("停服后不应写回旧 token: %q", got)
	}
}

// TestStaleEntryRecapturedWhenLiveUnmanaged 覆盖升级路径:旧版本从不删条目,
// 升级后首次接管时 live 已确认不含我方任何值,条目视为陈旧并重拍,旧快照只挪不删。
func TestStaleEntryRecapturedWhenLiveUnmanaged(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	old := `{"env":{"FOO":"months-ago"}}`
	writeFileT(t, path, old)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	current := `{"env":{"FOO":"today"}}`
	writeFileT(t, path, current)
	applyClaudeForTest(t)
	if got := snapshotBytesT(t, "claude-settings.json"); got != current {
		t.Fatalf("陈旧条目应重拍成当前 live: %q", got)
	}
	if archived := archivedSnapshotsT(t, "claude-settings.json"); len(archived) != 1 || archived[0] != old {
		t.Fatalf("被覆盖的旧快照应挪进归档: %q", archived)
	}
}

func TestStaleEntryKeptWhenLiveUnparseable(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"FOO":"bar"}}`
	writeFileT(t, path, original)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	_, capturedAt, _ := SnapshotInfo(serverconfig.ClientClaudeCode)
	writeFileT(t, path, `{half written`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	_, again, _ := SnapshotInfo(serverconfig.ClientClaudeCode)
	if got := snapshotBytesT(t, "claude-settings.json"); got != original || again != capturedAt {
		t.Fatalf("live 无法严格解析时不得重拍: snap=%q at=%d/%d", got, again, capturedAt)
	}
}

// TestStaleRecaptureRejectedWhenCodexConfigStillTemplate:接管期间 codex login 重写了
// auth.json(占位 key 消失),config.toml 仍是本应用模板,不能当成陈旧条目重拍。
func TestStaleRecaptureRejectedWhenCodexConfigStillTemplate(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	userConfig := "model = \"gpt-user\"\n"
	writeFileT(t, authPath, `{"tokens":{"access_token":"a"}}`)
	writeFileT(t, configPath, userConfig)
	applyCodexForTest(t)
	writeFileT(t, authPath, `{"tokens":{"access_token":"relogin"}}`)
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if got := snapshotBytesT(t, "codex-config.toml"); got != userConfig {
		t.Fatalf("唯一一份干净 config 快照被模板覆盖: %q", got)
	}
}

// TestStaleRecaptureRejectedWhenClaudeAliasesRemain:外部工具只改了 token 与 BASE_URL,
// 5 个 vibeone-* 模型键还在,不能把它们重拍进快照。
func TestStaleRecaptureRejectedWhenClaudeAliasesRemain(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"FOO":"bar"}}`
	writeFileT(t, path, original)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) {
		env["ANTHROPIC_AUTH_TOKEN"] = "sk-external"
		env["ANTHROPIC_BASE_URL"] = "https://external.example"
	})
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	if got := snapshotBytesT(t, "claude-settings.json"); got != original {
		t.Fatalf("仍含别名的 live 不得重拍: %q", got)
	}
}

// TestResidueCaptureMovesExistingSnapshotAside:用户按「快照记录已损坏」提示删掉 manifest
// 后重新接管,清洗后的空 Codex config 不能覆盖唯一一份干净快照。
func TestResidueCaptureMovesExistingSnapshotAside(t *testing.T) {
	setTempHome(t)
	configPath, _ := codexConfigPath()
	userConfig := "model = \"gpt-user\"\n"
	writeFileT(t, configPath, userConfig)
	applyCodexForTest(t)
	if err := os.Remove(manifestPath()); err != nil {
		t.Fatal(err)
	}
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if got := snapshotBytesT(t, "codex-config.toml"); got != "" {
		t.Fatalf("残留态 config 快照应清洗为空: %q", got)
	}
	if archived := archivedSnapshotsT(t, "codex-config.toml"); len(archived) != 1 || archived[0] != userConfig {
		t.Fatalf("旧快照应挪进归档而不是被覆盖: %q", archived)
	}
}

// TestCaptureSanitizesOurValuesWithoutPlaceholder:占位 key 没命中,但 live 里仍有我方值
// (别名、模板),同样按字段清洗,不能只在占位命中时才清洗。
func TestCaptureSanitizesOurValuesWithoutPlaceholder(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"model":"vibeone-opus","env":{"ANTHROPIC_AUTH_TOKEN":"sk-real","ANTHROPIC_MODEL":"vibeone-sonnet"}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	snap := snapshotBytesT(t, "claude-settings.json")
	if strings.Contains(snap, "vibeone-") || !strings.Contains(snap, "sk-real") {
		t.Fatalf("应只剥我方值、保留用户 token: %s", snap)
	}
	configPath, _ := codexConfigPath()
	writeFileT(t, configPath, codexConfigForRelay(restoreTestRelay, "high"))
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if got := snapshotBytesT(t, "codex-config.toml"); got != "" {
		t.Fatalf("模板 config 不能存成恢复基线: %q", got)
	}
}

func TestRestoreWithoutSnapshotStripsClaudeResidue(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	if err := applyClaude(restoreTestRelay); err != nil {
		t.Fatal(err)
	}
	editClaudeLive(t, path, func(settings map[string]any, _ map[string]any) {
		settings["hooks"] = map[string]any{}
	})
	if err := RestoreWithoutSnapshot(serverconfig.ClientClaudeCode, restoreTestRelay); err != nil {
		t.Fatalf("无快照时 Claude 应只剥我方值: %v", err)
	}
	text := mustReadT(t, path)
	if strings.Contains(text, "vibeone-") || strings.Contains(text, "18081") || !strings.Contains(text, "hooks") || !strings.Contains(text, "FOO") {
		t.Fatalf("剥离结果不对: %s", text)
	}
	if err := RestoreWithoutSnapshot(serverconfig.ClientCodex, restoreTestRelay); err == nil || !strings.Contains(err.Error(), "尚未保存原始快照") {
		t.Fatalf("Codex 无快照应维持原错误: %v", err)
	}
}

func TestLiveFreeOfTakeover(t *testing.T) {
	setTempHome(t)
	if !LiveFreeOfTakeover(serverconfig.ClientClaudeCode) || !LiveFreeOfTakeover(serverconfig.ClientCodex) {
		t.Fatal("文件都不存在时没有任何接管痕迹")
	}
	path, _ := claudeSettingsPath()
	for live, want := range map[string]bool{
		`{"env":{"FOO":"bar"}}`:                                      true,
		`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3456"}}`:     true,
		`{"model":"vibeone-opus"}`:                                   false,
		`{"env":{"ANTHROPIC_BASE_URL":"http://localhost:9/claude"}}`: false,
		`{broken`: false,
	} {
		writeFileT(t, path, live)
		if got := LiveFreeOfTakeover(serverconfig.ClientClaudeCode); got != want {
			t.Fatalf("claude live %s: got %v want %v", live, got, want)
		}
	}
	configPath, _ := codexConfigPath()
	writeFileT(t, configPath, "[model_providers.x]\nname = \"VibeOne\"\n")
	if LiveFreeOfTakeover(serverconfig.ClientCodex) {
		t.Fatal("config 里有 name=VibeOne 不算干净")
	}
}
