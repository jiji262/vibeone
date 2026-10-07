package clients

import (
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/overlay"
)

// codexMergedLive 是合并写入后的接管态:用户自有的表、注释与根键都在,
// 我方只占根部四个受管键与 [model_providers.custom]。
const codexMergedLive = "# my config\n" +
	"model = \"vibeone-main\"\n" +
	"model_reasoning_effort = \"high\"\n" +
	"approval_policy = \"never\"\n" +
	"model_provider = \"custom\"\n" +
	"disable_response_storage = true\n\n" +
	"[model_providers.custom]\n" +
	"name = \"VibeOne\"\n" +
	"base_url = \"http://127.0.0.1:18081/codex/v1\"\n" +
	"wire_api = \"responses\"\n" +
	"requires_openai_auth = false\n\n" +
	"[mcp_servers.docs]\n" +
	"command = \"npx\"\n\n" +
	"[projects.\"/work\"]\n" +
	"trust_level = \"trusted\"\n"

func writeCodexLiveT(t *testing.T, auth string, config string) {
	t.Helper()
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, auth)
	writeFileT(t, configPath, config)
}

// TestDetectCodexTableAware:漂移判定按表定位。用户别的表里同名键排在前面时不能误判漂移;
// 根部 model 被删、只在 profile 里出现别名时不能误判一致。
func TestDetectCodexTableAware(t *testing.T) {
	setTempHome(t)
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "high"}
	userTableFirst := strings.Replace(codexMergedLive, "[model_providers.custom]",
		"[model_providers.openrouter]\nbase_url = \"https://openrouter.ai/api/v1\"\nwire_api = \"chat\"\n\n[model_providers.custom]", 1)
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, userTableFirst)
	state, err := Detect(serverconfig.ClientCodex, binding, restoreTestRelay)
	if err != nil || state.Drift || !state.Managed {
		t.Fatalf("用户表排在前面不应判漂移: %+v err=%v", state, err)
	}
	modelOnlyInProfile := strings.Replace(codexMergedLive, "model = \"vibeone-main\"\n", "", 1) +
		"\n[profiles.fast]\nmodel = \"vibeone-main\"\n"
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, modelOnlyInProfile)
	if state, _ = Detect(serverconfig.ClientCodex, binding, restoreTestRelay); !state.Drift {
		t.Fatalf("根部 model 缺失应判漂移: %+v", state)
	}
	providerSwitched := strings.Replace(codexMergedLive, "model_provider = \"custom\"", "model_provider = \"openai\"", 1)
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, providerSwitched)
	if state, _ = Detect(serverconfig.ClientCodex, binding, restoreTestRelay); !state.Drift {
		t.Fatalf("model_provider 不再指向中继应判漂移: %+v", state)
	}
}

// TestDetectCodexManagedByProviderTable:auth.json 不是占位 key(例如接管期间重新登录),
// 但 config.toml 仍经我方表指向回环中继时,同样算已接管;只有表名像我方、地址不是回环不算。
func TestDetectCodexManagedByProviderTable(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{"tokens":{"access_token":"relogin"}}`, codexMergedLive)
	state, _ := Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, restoreTestRelay)
	if !state.Managed {
		t.Fatalf("经我方表指向中继应算已接管: %+v", state)
	}
	remote := strings.Replace(codexMergedLive, "http://127.0.0.1:18081/codex/v1", "https://relay.example/v1", 1)
	writeCodexLiveT(t, `{"tokens":{"access_token":"relogin"}}`, remote)
	if state, _ = Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, restoreTestRelay); state.Managed {
		t.Fatalf("非回环地址不算已接管: %+v", state)
	}
}

// TestImportUsesActiveProviderTable:收录取 model_provider 指向的那张表,而不是文件里第一个 base_url。
func TestImportUsesActiveProviderTable(t *testing.T) {
	setTempHome(t)
	config := "model_provider = \"openrouter\"\n\n" +
		"[model_providers.custom]\nbase_url = \"https://stale.example/v1\"\n\n" +
		"[model_providers.openrouter]\nbase_url = \"https://openrouter.ai/api/v1\"\n"
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"sk-or"}`, config)
	draft, err := ImportExisting(serverconfig.ClientCodex)
	if err != nil || !draft.Found || draft.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("应收录生效中的 provider 表: %+v err=%v", draft, err)
	}
	builtin := "model_provider = \"openai\"\n\n[model_providers.other]\nbase_url = \"https://other.example/v1\"\n"
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"sk-or"}`, builtin)
	if draft, _ = ImportExisting(serverconfig.ClientCodex); draft.Found {
		t.Fatalf("生效 provider 没有自己的表时不得拿别的表充数: %+v", draft)
	}
}

// TestCodexResidueStripsOnlyOwnedKeys:残留清洗只剥我方写入的根键与 [model_providers.custom],
// 用户的注释、根键、MCP 与项目信任保留;纯模板残留仍清成空(官方默认),与旧行为一致。
func TestCodexResidueStripsOnlyOwnedKeys(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, codexMergedLive)
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	snap := snapshotBytesT(t, "codex-config.toml")
	want := "# my config\napproval_policy = \"never\"\n\n[mcp_servers.docs]\ncommand = \"npx\"\n\n" +
		"[projects.\"/work\"]\ntrust_level = \"trusted\"\n"
	if snap != want {
		t.Fatalf("残留清洗结果不对:\n got=%q\nwant=%q", snap, want)
	}
	if err := overlay.ValidateCodexTOML([]byte(snap)); err != nil {
		t.Fatalf("清洗结果必须是合法 TOML: %v", err)
	}
	for name, input := range map[string]string{
		"template":    codexConfigForRelay(restoreTestRelay, "max"),
		"unparseable": "model = \"vibeone-main\"\n[broken\n",
	} {
		if got := string(sanitizeCapturedSnapshot("codex-config.toml", []byte(input), true)); got != "" {
			t.Fatalf("%s 残留应清成空: %q", name, got)
		}
	}
}

// TestCodexResidueKeepsOriginalWithoutOurValues:占位 key 已写入、config.toml 还没写到
// (两文件写入之间崩溃),config 仍是用户原文,快照必须原样保留。
func TestCodexResidueKeepsOriginalWithoutOurValues(t *testing.T) {
	original := "model_provider = \"openrouter\"\nmodel = \"gpt-user\"\n\n[model_providers.openrouter]\nbase_url = \"https://openrouter.ai/api/v1\"\n"
	if got := string(sanitizeCapturedSnapshot("codex-config.toml", []byte(original), true)); got != original {
		t.Fatalf("没有我方值的原文不得被清洗: %q", got)
	}
}
