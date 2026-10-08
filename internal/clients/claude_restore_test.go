package clients

import (
	"os"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

const restoreTestRelay = "http://127.0.0.1:18081"

// applyClaudeForTest 走真实 Apply(先快照再写),返回 settings.json 路径。
func applyClaudeForTest(t *testing.T) string {
	t.Helper()
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	if err := Apply(serverconfig.ClientClaudeCode, binding, restoreTestRelay); err != nil {
		t.Fatalf("apply: %v", err)
	}
	path, _ := claudeSettingsPath()
	return path
}

// editClaudeLive 在接管期间按 mutate 改写 live(模拟用户或第三方工具编辑)。
func editClaudeLive(t *testing.T, path string, mutate func(settings map[string]any, env map[string]any)) {
	t.Helper()
	settings, err := readClaudeSettings()
	if err != nil {
		t.Fatalf("read live: %v", err)
	}
	env, _ := settings["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
		settings["env"] = env
	}
	mutate(settings, env)
	encoded, err := encodeJSONFile(settings)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	writeFileT(t, path, string(encoded))
}

func restoreClaudeForTest(t *testing.T) map[string]any {
	t.Helper()
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	settings, err := readClaudeSettings()
	if err != nil {
		t.Fatalf("read restored: %v", err)
	}
	return settings
}

// TestRestoreClaudeByteExactWhenUntouched 钉住旧行为:接管期间没人动过文件时,
// 恢复结果逐字节等于原文(含非常规缩进、原本没有 env 段、env 为空对象三种形态)。
func TestRestoreClaudeByteExactWhenUntouched(t *testing.T) {
	originals := map[string]string{
		"odd_layout": "{\n \"env\": {\"FOO\":\"bar\"},   \"hooks\": {}\n}\n",
		"no_env":     `{"statusLine":{"type":"command"}}`,
		"empty_env":  `{"env":{},"model":"opus"}`,
		"empty_file": "",
	}
	for name, original := range originals {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			path, _ := claudeSettingsPath()
			writeFileT(t, path, original)
			applyClaudeForTest(t)
			if err := Restore(serverconfig.ClientClaudeCode); err != nil {
				t.Fatalf("restore: %v", err)
			}
			data, _ := os.ReadFile(path)
			if string(data) != original {
				t.Fatalf("未改动时恢复必须逐字节等于原文:\n got=%q\nwant=%q", data, original)
			}
		})
	}
}

func TestRestoreClaudeKeepsHooksAddedDuringTakeover(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(settings map[string]any, env map[string]any) {
		settings["hooks"] = map[string]any{"PostToolUse": []any{}}
		settings["permissions"] = map[string]any{"allow": []any{"Bash(ls)"}}
		env["API_TIMEOUT_MS"] = "600000"
	})
	settings := restoreClaudeForTest(t)
	if _, ok := settings["hooks"]; !ok {
		t.Fatalf("接管期间新增的 hooks 被回滚: %v", settings)
	}
	if _, ok := settings["permissions"]; !ok {
		t.Fatalf("接管期间新增的 permissions 被回滚: %v", settings)
	}
	env, _ := settings["env"].(map[string]any)
	if env["FOO"] != "bar" || env["API_TIMEOUT_MS"] != "600000" {
		t.Fatalf("用户 env 未保留: %v", env)
	}
	for _, key := range claudeManagedEnvKeys {
		if _, has := env[key]; has {
			t.Fatalf("受管键 %s 未清除: %v", key, env)
		}
	}
}

func TestRestoreClaudeKeepsExternalManagedKeyEdit(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://orig.example","ANTHROPIC_AUTH_TOKEN":"sk-orig"}}`)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) {
		env["ANTHROPIC_BASE_URL"] = "https://cc-switch.example"
	})
	file := clientFiles(serverconfig.ClientClaudeCode)[0]
	manifest, err := loadManifest()
	if err != nil {
		t.Fatal(err)
	}
	conflicts, err := restoreClaude(file, manifest.Clients[serverconfig.ClientClaudeCode])
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if len(conflicts) != 1 || conflicts[0] != "env.ANTHROPIC_BASE_URL" {
		t.Fatalf("冲突应只有被外部改过的 BASE_URL: %v", conflicts)
	}
	settings, _ := readClaudeSettings()
	env, _ := settings["env"].(map[string]any)
	if env["ANTHROPIC_BASE_URL"] != "https://cc-switch.example" {
		t.Fatalf("外部工具写入的受管键应保留: %v", env)
	}
	if env["ANTHROPIC_AUTH_TOKEN"] != "sk-orig" {
		t.Fatalf("仍是我方值的受管键应换回快照原值: %v", env)
	}
	if _, has := env["ANTHROPIC_MODEL"]; has {
		t.Fatalf("快照里没有的受管键应删除: %v", env)
	}
}

func TestRestoreClaudeExistedFalseDeletesOnlyWhenEmpty(t *testing.T) {
	t.Run("untouched_deletes_file", func(t *testing.T) {
		setTempHome(t)
		path := applyClaudeForTest(t)
		restoreClaudeForTest(t)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("捕获时不存在、接管期间未新增内容,恢复后应删除: %v", err)
		}
	})
	t.Run("user_content_keeps_file", func(t *testing.T) {
		setTempHome(t)
		path := applyClaudeForTest(t)
		editClaudeLive(t, path, func(settings map[string]any, _ map[string]any) {
			settings["hooks"] = map[string]any{"Stop": []any{}}
		})
		settings := restoreClaudeForTest(t)
		if _, ok := settings["hooks"]; !ok {
			t.Fatalf("接管期间新建的内容不能随文件一起删掉: %v", settings)
		}
		if strings.Contains(mustReadT(t, path), "vibeone-") {
			t.Fatalf("我方值未剥净: %s", mustReadT(t, path))
		}
	})
}

func TestRestoreClaudeFallsBackToWholeFileOnInvalidJSON(t *testing.T) {
	for name, live := range map[string]string{
		"invalid_json":   `{not json`,
		"top_not_object": `[1,2]`,
		"env_not_object": `{"env":"broken","hooks":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			path, _ := claudeSettingsPath()
			original := `{"env":{"FOO":"bar"}}`
			writeFileT(t, path, original)
			applyClaudeForTest(t)
			writeFileT(t, path, live)
			if err := Restore(serverconfig.ClientClaudeCode); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got := mustReadT(t, path); got != original {
				t.Fatalf("无法字段级合并时应整份写回快照: %q", got)
			}
		})
	}
}

// TestRestoreClaudeStripsAliasPersistedByModelCommand 覆盖 /model 把别名持久化到
// 受管键以外位置的情形:停服后这些 vibeone-* 值留着,Claude Code 会拿别名请求真实上游。
func TestRestoreClaudeStripsAliasPersistedByModelCommand(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"},"outputStyle":"concise"}`)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(settings map[string]any, env map[string]any) {
		settings["model"] = "vibeone-opus"
		settings["hooks"] = map[string]any{"Stop": []any{}}
		env["ANTHROPIC_SMALL_FAST_MODEL"] = "vibeone-haiku"
		env["CLAUDE_CODE_SUBAGENT_MODEL"] = "vibeone-sonnet"
		env["MY_PROXY"] = "http://127.0.0.1:18081/claude"
	})
	settings := restoreClaudeForTest(t)
	text := mustReadT(t, path)
	if strings.Contains(text, "vibeone-") || strings.Contains(text, "18081") {
		t.Fatalf("散落在其它键里的我方值未剥净: %s", text)
	}
	if _, ok := settings["hooks"]; !ok || settings["outputStyle"] != "concise" {
		t.Fatalf("用户自有设置被误删: %s", text)
	}
}

func TestRestoreClaudeRestoresSnapshotValueOfAliasKey(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"model":"opus"}`)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(settings map[string]any, _ map[string]any) {
		settings["model"] = "vibeone-fable"
		settings["hooks"] = map[string]any{}
	})
	settings := restoreClaudeForTest(t)
	if settings["model"] != "opus" {
		t.Fatalf("快照里有原值的键应还原成原值: %v", settings)
	}
}

// TestRestoreClaudeKeepsUserDeletionDuringTakeover:接管期间用户删掉自己的键(FOO),
// 恢复不再把它写回(旧语义整份回滚会把它带回来)。
func TestRestoreClaudeKeepsUserDeletionDuringTakeover(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar","KEEP":"1"}}`)
	applyClaudeForTest(t)
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) { delete(env, "FOO") })
	restoreClaudeForTest(t)
	if text := mustReadT(t, path); strings.Contains(text, "FOO") || strings.Contains(text, "vibeone-") || !strings.Contains(text, "KEEP") {
		t.Fatalf("应保留用户的删除且剥掉我方值: %q", text)
	}
}

func mustReadT(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}
