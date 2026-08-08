package clients

import (
	"os"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestDetectManagedAndDrift(t *testing.T) {
	setTempHome(t)
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	base := "http://127.0.0.1:18081"
	// 未安装、未接管:启用绑定但没写盘 → 漂移(接管异常)
	state, err := Detect(serverconfig.ClientClaudeCode, binding, base)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if state.Installed || state.Managed || !state.Drift {
		t.Fatalf("初始状态不对: %+v", state)
	}
	// 正常接管后:installed/managed/snapshot 全真,无漂移
	if err := Apply(serverconfig.ClientClaudeCode, binding, base); err != nil {
		t.Fatalf("apply: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, binding, base)
	if !state.Installed || !state.Managed || state.Drift || !state.SnapshotCaptured || state.SnapshotCapturedAt <= 0 {
		t.Fatalf("接管后状态不对: %+v", state)
	}
	// 外部工具改掉 base_url → 漂移
	path, _ := claudeSettingsPath()
	settings := readJSONObjectLoose(path)
	env, _ := settings["env"].(map[string]any)
	env["ANTHROPIC_BASE_URL"] = "https://external-tool.example"
	encoded, _ := encodeJSONFile(settings)
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatalf("模拟外部改动失败: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, binding, base)
	if !state.Drift {
		t.Fatal("外部改动应判定漂移")
	}
	// 未启用绑定不判漂移
	state, _ = Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, base)
	if state.Drift {
		t.Fatal("未启用不判漂移")
	}
	// 未知客户端报错
	if _, err := Detect("grok", binding, base); err == nil {
		t.Fatal("未知客户端应报错")
	}
}

func TestDetectCodexDriftOnReasoningEffortChange(t *testing.T) {
	setTempHome(t)
	base := "http://127.0.0.1:18081"
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "high"}
	if err := Apply(serverconfig.ClientCodex, binding, base); err != nil {
		t.Fatalf("apply: %v", err)
	}
	state, _ := Detect(serverconfig.ClientCodex, binding, base)
	if state.Drift {
		t.Fatalf("刚接管不应漂移: %+v", state)
	}
	// 配置里改了 effort 但尚未重新 apply → 漂移(提示用户重新应用)
	binding.ReasoningEffort = "xhigh"
	state, _ = Detect(serverconfig.ClientCodex, binding, base)
	if !state.Drift {
		t.Fatal("effort 变更未重新 apply 应判定漂移")
	}
}

func TestDetectCodexLoginMaterial(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-relay","tokens":{"id_token":"x"}}`)
	state, err := Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if err != nil || !state.CodexLoginMaterial {
		t.Fatalf("OAuth tokens 应判定为登录材料: %+v err=%v", state, err)
	}
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-only","auth_mode":"apikey"}`)
	state, _ = Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if state.CodexLoginMaterial {
		t.Fatal("纯 API key 不算登录材料")
	}
	writeFileT(t, authPath, `{"auth_mode":"chatgpt"}`)
	state, _ = Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if !state.CodexLoginMaterial {
		t.Fatal("具名 auth_mode 应判定为登录材料")
	}
}

func TestDetectDegradesOnCorruptManifest(t *testing.T) {
	setTempHome(t)
	writeFileT(t, manifestPath(), `{corrupt`)
	state, err := Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if err != nil {
		t.Fatalf("manifest 损坏时 Detect 应降级为状态位而非报错: %v", err)
	}
	if !state.SnapshotBroken || state.SnapshotCaptured {
		t.Fatalf("损坏应体现为 SnapshotBroken: %+v", state)
	}
	// 对照:manifest 完好时 SnapshotBroken 恒为 false
	if err := os.Remove(manifestPath()); err != nil {
		t.Fatalf("remove: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if state.SnapshotBroken {
		t.Fatalf("无 manifest 不算损坏: %+v", state)
	}
}

func TestScanTOMLStringAvoidsPrefixCollision(t *testing.T) {
	text := "model_provider = \"custom\"\nmodel = \"cursorhub-main\"\n"
	if got := scanTOMLString(text, "model"); got != "cursorhub-main" {
		t.Fatalf("model = %q", got)
	}
	if got := scanTOMLString(text, "model_provider"); got != "custom" {
		t.Fatalf("model_provider = %q", got)
	}
	if got := scanTOMLString(text, "missing"); got != "" {
		t.Fatalf("缺失键应返回空: %q", got)
	}
}

func TestImportExisting(t *testing.T) {
	setTempHome(t)
	draft, err := ImportExisting(serverconfig.ClientClaudeCode)
	if err != nil || draft.Found {
		t.Fatalf("无文件不应命中: %+v err=%v", draft, err)
	}
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://relay.example","ANTHROPIC_AUTH_TOKEN":"sk-real"}}`)
	draft, _ = ImportExisting(serverconfig.ClientClaudeCode)
	if !draft.Found || draft.BaseURL != "https://relay.example" || draft.APIKey != "sk-real" || draft.ProviderType != "anthropic" {
		t.Fatalf("claude 收录不对: %+v", draft)
	}
	// 本应用残留(localhost + 占位 key)不算第三方配置
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:18081/claude","ANTHROPIC_AUTH_TOKEN":"cursorhub-relay"}}`)
	draft, _ = ImportExisting(serverconfig.ClientClaudeCode)
	if draft.Found {
		t.Fatal("localhost 残留不应收录")
	}
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-openai"}`)
	writeFileT(t, configPath, "[model_providers.custom]\nbase_url = \"https://api.example/v1\"\n")
	draft, _ = ImportExisting(serverconfig.ClientCodex)
	if !draft.Found || draft.BaseURL != "https://api.example/v1" || draft.APIKey != "sk-openai" || draft.ProviderType != "openai" {
		t.Fatalf("codex 收录不对: %+v", draft)
	}
	if _, err := ImportExisting("grok"); err == nil {
		t.Fatal("未知客户端应报错")
	}
}
