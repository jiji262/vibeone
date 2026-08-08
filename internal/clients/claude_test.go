package clients

import (
	"os"
	"testing"
)

func TestApplyClaudeMergesEnvAndPreservesOtherKeys(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"API_TIMEOUT_MS":"600000","ANTHROPIC_BASE_URL":"https://old.example"},"statusLine":{"type":"command"},"hooks":{"PostToolUse":[]}}`)
	if err := applyClaude("http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	settings := readJSONObjectLoose(path)
	env, _ := settings["env"].(map[string]any)
	expect := map[string]string{
		"ANTHROPIC_BASE_URL":             "http://127.0.0.1:18081/claude",
		"ANTHROPIC_AUTH_TOKEN":           "cursorhub-relay",
		"ANTHROPIC_MODEL":                "cursorhub-sonnet",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "cursorhub-haiku",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "cursorhub-sonnet",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "cursorhub-opus",
		"ANTHROPIC_DEFAULT_FABLE_MODEL":  "cursorhub-fable",
		"API_TIMEOUT_MS":                 "600000", // 用户自己的 env 变量必须保留
	}
	for key, want := range expect {
		if got, _ := env[key].(string); got != want {
			t.Fatalf("env[%s] = %q, want %q", key, got, want)
		}
	}
	if _, has := settings["statusLine"]; !has {
		t.Fatal("statusLine 顶层键被吞掉")
	}
	if _, has := settings["hooks"]; !has {
		t.Fatal("hooks 顶层键被吞掉")
	}
	// 写盘前应产生备份
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) != 1 {
		t.Fatalf("应有 1 份写前备份: err=%v n=%d", err, len(entries))
	}
}

func TestApplyClaudeRejectsInvalidJSON(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{invalid`)
	if err := applyClaude("http://127.0.0.1:18081"); err == nil {
		t.Fatal("非法 JSON 应中止写入")
	}
	data, _ := os.ReadFile(path)
	if string(data) != `{invalid` {
		t.Fatalf("中止时不得改动磁盘文件: %q", data)
	}
	// 顶层非对象同样中止
	writeFileT(t, path, `[1,2,3]`)
	if err := applyClaude("http://127.0.0.1:18081"); err == nil {
		t.Fatal("顶层非对象应中止写入")
	}
}

func TestApplyClaudeCreatesFileWhenMissing(t *testing.T) {
	setTempHome(t)
	if err := applyClaude("http://127.0.0.1:18081/"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	path, _ := claudeSettingsPath()
	env, _ := readJSONObjectLoose(path)["env"].(map[string]any)
	if got, _ := env["ANTHROPIC_AUTH_TOKEN"].(string); got != "cursorhub-relay" {
		t.Fatalf("占位 key 未写入: %q", got)
	}
	// relayBaseURL 尾斜杠应被归一,不产生 //claude
	if got, _ := env["ANTHROPIC_BASE_URL"].(string); got != "http://127.0.0.1:18081/claude" {
		t.Fatalf("BASE_URL = %q", got)
	}
	// 首次写入(文件原不存在)不产生备份
	if entries, err := os.ReadDir(backupsDirPath()); err == nil && len(entries) != 0 {
		t.Fatal("首次写入不应产生备份")
	}
}
