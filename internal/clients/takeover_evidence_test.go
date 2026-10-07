package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// TestApplyRestoreKeepsUserOwnLookalikeClaudeValues 钉住旧行为:用户自己的本机服务地址
// (回环且以 /claude 结尾,例如自建中转)与自定义的 vibeone- 字符串不是接管证据,
// 首次捕获不得剥掉它们,Apply→Restore 后逐字节等于原文(与 73c6d5f 一致)。
func TestApplyRestoreKeepsUserOwnLookalikeClaudeValues(t *testing.T) {
	originals := map[string]string{
		"loopback_base_url": `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3000/claude","ANTHROPIC_AUTH_TOKEN":"cr_user"}}`,
		"custom_env_tag":    `{"env":{"FOO":"bar","MY_TAG":"vibeone-dev"}}`,
		"top_level_other":   `{"statusLine":{"type":"command"},"note":"http://localhost:9/claude"}`,
	}
	for name, original := range originals {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			path, _ := claudeSettingsPath()
			writeFileT(t, path, original)
			applyClaudeForTest(t)
			if got := snapshotBytesT(t, "claude-settings.json"); got != original {
				t.Fatalf("没有接管证据时快照必须原样:\n got=%q\nwant=%q", got, original)
			}
			if err := Restore(serverconfig.ClientClaudeCode); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got := mustReadT(t, path); got != original {
				t.Fatalf("Apply→Restore 必须逐字节等于原文:\n got=%q\nwant=%q", got, original)
			}
		})
	}
}

// TestApplyRestoreKeepsUserOwnLoopbackCodexBaseURL:Codex 侧同一判据缺陷。用户自己的
// 回环 /codex/v1 地址不是模板证据,快照不得清空 config.toml。
func TestApplyRestoreKeepsUserOwnLoopbackCodexBaseURL(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	userAuth := `{"OPENAI_API_KEY":"sk-user"}`
	userConfig := "model_provider = \"local\"\nmodel = \"gpt-user\"\n\n[model_providers.local]\nname = \"local\"\nbase_url = \"http://127.0.0.1:8080/codex/v1\"\n"
	writeFileT(t, authPath, userAuth)
	writeFileT(t, configPath, userConfig)
	applyCodexForTest(t)
	if got := snapshotBytesT(t, "codex-config.toml"); got != userConfig {
		t.Fatalf("没有模板证据时 config 快照必须原样: %q", got)
	}
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := mustReadT(t, configPath); got != userConfig {
		t.Fatalf("config.toml 必须逐字节还原: %q", got)
	}
	if got := mustReadT(t, authPath); got != userAuth {
		t.Fatalf("auth.json 必须逐字节还原: %q", got)
	}
}

// TestRestoreWithoutSnapshotLeavesUserLoopbackAlone:没有快照、live 只有用户自己的回环
// /claude 地址时,无快照恢复是 no-op,文件逐字节不变,也不写备份。
func TestRestoreWithoutSnapshotLeavesUserLoopbackAlone(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3000/claude","ANTHROPIC_AUTH_TOKEN":"cr_user"}}`
	writeFileT(t, path, original)
	if err := RestoreWithoutSnapshot(serverconfig.ClientClaudeCode, restoreTestRelay); err != nil {
		t.Fatalf("无证据时应为 no-op: %v", err)
	}
	if got := mustReadT(t, path); got != original {
		t.Fatalf("无证据时文件必须逐字节不变: %q", got)
	}
	if entries, _ := os.ReadDir(backupsDirPath()); len(entries) != 0 {
		t.Fatalf("no-op 不应写备份: %d 份", len(entries))
	}
}

// TestLiveMayCarryTakeover 钉住无快照恢复的入口判据:只认无歧义的接管证据,
// 读不了或解析失败时无法排除,交给无快照恢复报错。
func TestLiveMayCarryTakeover(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	for live, want := range map[string]bool{
		``:                      false,
		`{"env":{"FOO":"bar"}}`: false,
		`{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3000/claude"}}`: false,
		`{"env":{"MY_TAG":"vibeone-dev"}}`:                              false,
		`{"env":{"ANTHROPIC_AUTH_TOKEN":"vibeone-relay"}}`:              true,
		`{"env":{"ANTHROPIC_API_KEY":"vibeone-relay"}}`:                 true,
		`{"env":{"ANTHROPIC_DEFAULT_OPUS_MODEL":"vibeone-opus"}}`:       true,
		`{"model":"vibeone-opus"}`:                                      true,
		`{broken`:                                                       true,
	} {
		writeFileT(t, path, live)
		if got := LiveMayCarryTakeover(serverconfig.ClientClaudeCode); got != want {
			t.Fatalf("claude live %q: got %v want %v", live, got, want)
		}
	}
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	for _, tc := range []struct {
		auth, config string
		want         bool
	}{
		{`{"tokens":{}}`, "[model_providers.x]\nbase_url = \"http://127.0.0.1:8080/codex/v1\"\n", false},
		{`{"OPENAI_API_KEY":"vibeone-relay"}`, "", true},
		{`{"tokens":{}}`, "[model_providers.x]\nname = \"VibeOne\"\n", true},
		{`{"tokens":{}}`, "model = \"vibeone-codex\"\n", true},
		{`{broken`, "", true},
	} {
		writeFileT(t, authPath, tc.auth)
		writeFileT(t, configPath, tc.config)
		if got := LiveMayCarryTakeover(serverconfig.ClientCodex); got != tc.want {
			t.Fatalf("codex auth=%q config=%q: got %v want %v", tc.auth, tc.config, got, tc.want)
		}
	}
	if err := os.RemoveAll(filepath.Dir(authPath)); err != nil {
		t.Fatal(err)
	}
	if LiveMayCarryTakeover(serverconfig.ClientCodex) {
		t.Fatal("文件都不存在时没有接管证据")
	}
}
