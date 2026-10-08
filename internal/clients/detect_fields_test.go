package clients

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func detectT(t *testing.T, clientID string, binding serverconfig.ClientBindingConfig) State {
	t.Helper()
	state, err := Detect(clientID, binding, restoreTestRelay)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	return state
}

func assertDriftFields(t *testing.T, state State, want ...string) {
	t.Helper()
	if !slices.Equal(state.DriftFields, want) {
		t.Fatalf("漂移明细 = %q,应为 %q", state.DriftFields, want)
	}
	if state.Drift != (len(want) > 0) {
		t.Fatalf("Drift 必须与明细一致: %+v", state)
	}
}

// TestDetectReportsDriftFields:漂移时逐项列出不一致的受管字段,顺序固定;没有漂移、未启用时为空。
func TestDetectReportsDriftFields(t *testing.T) {
	setTempHome(t)
	enabled := serverconfig.ClientBindingConfig{Enabled: true}
	path := applyClaudeForTest(t)
	assertDriftFields(t, detectT(t, serverconfig.ClientClaudeCode, enabled))
	editClaudeLive(t, path, func(_ map[string]any, env map[string]any) {
		env["ANTHROPIC_MODEL"] = "claude-opus-5"
		env["ANTHROPIC_BASE_URL"] = "https://gateway.example"
		env["ANTHROPIC_API_KEY"] = "sk-not-checked"
	})
	assertDriftFields(t, detectT(t, serverconfig.ClientClaudeCode, enabled), "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL")
	assertDriftFields(t, detectT(t, serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}))

	applyCodexForTest(t)
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, enabled))
	editCodexLiveT(t, func(live string) string {
		return strings.Replace(live, "model = \"vibeone-main\"", "model = \"gpt-5.6\"", 1)
	})
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-other"}`)
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, enabled), "OPENAI_API_KEY", "model")
	effort := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "low"}
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, effort), "OPENAI_API_KEY", "model", "model_reasoning_effort")
}

// TestDetectCodexDriftFieldsCoverProviderTable:我方表被换成用户自己的表、地址被改时,列出表内字段与 model_provider;
// config.toml 缺失或无法解析时无从逐项比对,统一报 config.toml。
func TestDetectCodexDriftFieldsCoverProviderTable(t *testing.T) {
	setTempHome(t)
	enabled := serverconfig.ClientBindingConfig{Enabled: true}
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		return strings.Replace(live, "/codex/v1", "/other/v1", 1)
	})
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, enabled), "base_url")
	editCodexLiveT(t, func(live string) string {
		live = strings.Replace(live, "model_provider = \"custom\"", "model_provider = \"mine\"", 1)
		return strings.Replace(live, "[model_providers.custom]", "[model_providers.mine]", 1)
	})
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, enabled), "model_provider", "base_url", "wire_api")
	editCodexLiveT(t, func(string) string { return "model = [unclosed\n" })
	assertDriftFields(t, detectT(t, serverconfig.ClientCodex, enabled), codexConfigDriftField)
}

// TestDetectStateJSONUnchangedWithoutDrift 钉住旧行为:没有漂移、没有恢复摘要时,
// 状态的 JSON 与旧版逐字段一致(新字段一律 omitempty,旧前端看不到差别)。
func TestDetectStateJSONUnchangedWithoutDrift(t *testing.T) {
	setTempHome(t)
	applyClaudeForTest(t)
	state := detectT(t, serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{Enabled: true})
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	want := []string{"clientId", "codexLoginMaterial", "drift", "installed", "managed", "snapshotBroken",
		"snapshotCaptured", "snapshotCapturedAt"}
	if !slices.Equal(keys, want) {
		t.Fatalf("无漂移时 JSON 字段集合 = %q,应与旧版一致 %q", keys, want)
	}
}
