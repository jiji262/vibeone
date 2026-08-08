package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCodexConfigTemplate(t *testing.T) {
	got := codexConfigForRelay("http://127.0.0.1:18081", "max")
	want := "model_provider = \"custom\"\n" +
		"model = \"cursorhub-main\"\n" +
		"model_reasoning_effort = \"xhigh\"\n" +
		"disable_response_storage = true\n\n" +
		"[model_providers.custom]\n" +
		"name = \"CursorHub\"\n" +
		"base_url = \"http://127.0.0.1:18081/codex/v1\"\n" +
		"wire_api = \"responses\"\n" +
		"requires_openai_auth = false\n"
	if got != want {
		t.Fatalf("模板不一致:\n---got---\n%s\n---want---\n%s", got, want)
	}
	if !strings.Contains(codexConfigForRelay("http://x", ""), `model_reasoning_effort = "high"`) {
		t.Fatal("空 reasoningEffort 应回退 high")
	}
}

func TestApplyCodexWritesBothFiles(t *testing.T) {
	setTempHome(t)
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "high"}
	if err := applyCodex(binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	authPath, _ := codexAuthPath()
	auth := readJSONObjectLoose(authPath)
	if got, _ := auth["OPENAI_API_KEY"].(string); got != "cursorhub-relay" {
		t.Fatalf("auth 占位 key = %q", got)
	}
	configPath, _ := codexConfigPath()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("config 未写入: %v", err)
	}
	if !strings.Contains(string(data), `wire_api = "responses"`) ||
		!strings.Contains(string(data), `base_url = "http://127.0.0.1:18081/codex/v1"`) {
		t.Fatalf("config 内容不对:\n%s", data)
	}
}

func TestApplyCodexRollsBackAuthOnConfigFailure(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"real"}`)
	// config 目标做成目录,写入必然失败
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := applyCodex(serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081"); err == nil {
		t.Fatal("config 写入失败应报错")
	}
	data, _ := os.ReadFile(authPath)
	if string(data) != `{"OPENAI_API_KEY":"real"}` {
		t.Fatalf("auth 未按原始字节回滚: %q", data)
	}
}

func TestApplyFullRoundTrip(t *testing.T) {
	setTempHome(t)
	claudePath, _ := claudeSettingsPath()
	originalClaude := `{"env":{"FOO":"bar"}}`
	writeFileT(t, claudePath, originalClaude)
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	if err := Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	// 幂等:重复 Apply 不报错,快照保持首次捕获内容
	if err := Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	snap, _ := os.ReadFile(filepath.Join(originalDirPath(), "claude-settings.json"))
	if string(snap) != originalClaude {
		t.Fatalf("快照被 re-apply 覆盖: %q", snap)
	}
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	data, _ := os.ReadFile(claudePath)
	if string(data) != originalClaude {
		t.Fatalf("恢复不一致: %q", data)
	}
	if err := Apply("grok", binding, "http://x"); err == nil {
		t.Fatal("未知客户端应报错")
	}
	if err := Apply(serverconfig.ClientCodex, binding, " "); err == nil {
		t.Fatal("空中继地址应报错")
	}
}
