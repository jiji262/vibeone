package clients

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// codexRequestAffectingConfig 带齐「接管期间中和」清单里的每一种写法,外加允许保留的 MCP 与项目信任。
// 抓包(codex 0.154,临时 CODEX_HOME + 本地假上游)证实:web_search、model_reasoning_summary、
// [features] / features.* 会改变请求体;forced_login_method = "chatgpt" 让 Codex 删掉占位 auth.json;
// 根级 profile 让 0.154 直接拒绝启动、旧版本可能绕开中继。其余几项在 0.154 下请求体不变,按红队清单保守移走。
const codexRequestAffectingConfig = "profile = \"work\"\n" +
	"service_tier = \"fast\"\n" +
	"web_search = \"live\"\n" +
	"model_reasoning_summary = \"detailed\"\n" +
	"model_supports_reasoning_summaries = true\n" +
	"model_verbosity = \"high\"\n" +
	"forced_login_method = \"chatgpt\"\n" +
	"preferred_auth_method = \"chatgpt\"\n" +
	"features.code_mode = true\n" +
	"model = \"gpt-5.5\"\n\n" +
	"[tools]\nweb_search = true\n\n" +
	"[features.multi_agent_v2]\nenabled = true\n\n" +
	"[mcp_servers.probe]\ncommand = \"python3\"\n\n" +
	"[projects.\"/work\"]\ntrust_level = \"trusted\"\n"

// codexRequestView 取出会影响请求的全部配置:受管与中和的根键,以及 [model_providers.custom]、
// [features]、[tools] 及其子表里的每个键。
func codexRequestView(t *testing.T, data string) map[string]string {
	t.Helper()
	doc, err := parseCodexDoc([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	view := map[string]string{}
	for _, field := range doc.root {
		head := field.Parts[0]
		if slices.Contains(codexManagedRootKeys, head) || slices.Contains(codexNeutralizedRootKeys, head) {
			view["root:"+strings.Join(field.Parts, ".")] = string(field.Value)
		}
	}
	for _, section := range doc.sections {
		parts := section.header.Parts
		custom := len(parts) >= 2 && parts[0] == codexProvidersKey && parts[1] == codexProviderID
		if !custom && !slices.Contains(codexNeutralizedTables, parts[0]) {
			continue
		}
		path := strings.Join(parts, ".")
		view[path] = "table"
		for _, field := range section.fields {
			view[path+":"+strings.Join(field.Parts, ".")] = string(field.Value)
		}
	}
	return view
}

// TestCodexMergeNeutralizesRequestAffectingKeys 是请求体差分的配置侧证明:同一份带中和清单的用户配置,
// 合并后会影响请求的部分与旧模板完全相同,只多出 MCP 与项目信任这类允许保留的表。
func TestCodexMergeNeutralizesRequestAffectingKeys(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexRequestAffectingConfig)
	applyCodexForTest(t)
	merged := readCodexConfigT(t)
	template := codexConfigForRelay(restoreTestRelay, "")
	if got, want := codexRequestView(t, merged), codexRequestView(t, template); !reflect.DeepEqual(got, want) {
		t.Fatalf("会影响请求的配置必须与旧模板一致:\n got=%v\nwant=%v", got, want)
	}
	for _, kept := range []string{"[mcp_servers.probe]\ncommand = \"python3\"\n", "[projects.\"/work\"]\ntrust_level = \"trusted\"\n"} {
		if !strings.Contains(merged, kept) {
			t.Fatalf("允许保留的表丢了 %q:\n%s", kept, merged)
		}
	}
	owned := codexEntryT(t).CodexOwned
	for _, key := range []string{"profile", "service_tier", "web_search", "model_reasoning_summary",
		"model_supports_reasoning_summaries", "model_verbosity", "forced_login_method", "preferred_auth_method", "features"} {
		if !strings.HasPrefix(owned.Root[key], key) {
			t.Fatalf("%s 应按原行记下: %q", key, owned.Root)
		}
	}
	if len(owned.Sections) != 2 || owned.Sections[0].Raw != "[tools]\nweb_search = true\n" ||
		owned.Sections[1].Raw != "[features.multi_agent_v2]\nenabled = true\n" {
		t.Fatalf("[tools] 与 [features.*] 应整张记下: %+v", owned.Sections)
	}
	state, _ := Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{Enabled: true}, restoreTestRelay)
	if state.Drift {
		t.Fatalf("中和后不应判漂移: %+v", state)
	}
}
