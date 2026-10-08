package clients

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/overlay"
)

// codexUserConfig 是一份典型的用户 config.toml:注释、根键、MCP、项目信任、profile 表都有。
const codexUserConfig = "# personal codex config\n" +
	"model = \"gpt-5.5\" # daily driver\n" +
	"approval_policy = \"on-request\"\n" +
	"sandbox_mode = \"workspace-write\"\n\n" +
	"[mcp_servers.docs]\n" +
	"command = \"npx\"\n" +
	"args = [\"-y\", \"docs-mcp\"]\n\n" +
	"[profiles.deep]\n" +
	"model_reasoning_effort = \"xhigh\"\n\n" +
	"[projects.\"/work\"]\n" +
	"trust_level = \"trusted\"\n"

func readCodexConfigT(t *testing.T) string {
	t.Helper()
	path, _ := codexConfigPath()
	return mustReadT(t, path)
}

func codexEntryT(t *testing.T) manifestClientState {
	t.Helper()
	manifest, err := loadManifest()
	if err != nil {
		t.Fatal(err)
	}
	return manifest.Clients[serverconfig.ClientCodex]
}

// TestCodexMergeTemplateIdenticalForEmptyBase 钉住旧行为:没有 config.toml 或内容为空时,
// 接管写出的文件与旧模板逐字节一致。
func TestCodexMergeTemplateIdenticalForEmptyBase(t *testing.T) {
	result, err := mergeCodexConfig(nil, codexTarget{relayBaseURL: restoreTestRelay, effort: "max"}, codexOwnership{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(result.output), codexConfigForRelay(restoreTestRelay, "max"); got != want {
		t.Fatalf("空文件合并结果必须等于模板:\n got=%q\nwant=%q", got, want)
	}
	setTempHome(t)
	applyCodexForTest(t)
	if got := readCodexConfigT(t); got != codexConfigForRelay(restoreTestRelay, "") {
		t.Fatalf("没有 config.toml 时必须写出旧模板: %q", got)
	}
	if entry := codexEntryT(t); entry.CodexOwned == nil || len(entry.CodexOwned.Root) != 0 || len(entry.CodexOwned.Sections) != 0 {
		t.Fatalf("空文件不应记录任何移走的原字节: %+v", entry.CodexOwned)
	}
}

// TestCodexMergeKeepsMCPAndProjects:用户的注释、根键、MCP、profile 表与项目信任原样保留,
// 受管根键换成我方值,[model_providers.custom] 写在根部之后,结果可被严格解析且不判漂移。
func TestCodexMergeKeepsMCPAndProjects(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{"tokens":{"access_token":"a"}}`, codexUserConfig)
	applyCodexForTest(t)
	got := readCodexConfigT(t)
	want := "# personal codex config\n" +
		"model = \"vibeone-main\"\n" +
		"approval_policy = \"on-request\"\n" +
		"sandbox_mode = \"workspace-write\"\n" +
		"model_provider = \"custom\"\n" +
		"model_reasoning_effort = \"high\"\n" +
		"disable_response_storage = true\n\n" +
		"[model_providers.custom]\n" +
		"name = \"VibeOne\"\n" +
		"base_url = \"http://127.0.0.1:18081/codex/v1\"\n" +
		"wire_api = \"responses\"\n" +
		"requires_openai_auth = false\n" +
		strings.TrimPrefix(codexUserConfig, "# personal codex config\nmodel = \"gpt-5.5\" # daily driver\n"+
			"approval_policy = \"on-request\"\nsandbox_mode = \"workspace-write\"\n")
	if got != want {
		t.Fatalf("合并结果不对:\n got=%q\nwant=%q", got, want)
	}
	if err := overlay.ValidateCodexTOML([]byte(got)); err != nil {
		t.Fatal(err)
	}
	state, _ := Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{Enabled: true}, restoreTestRelay)
	if state.Drift || !state.Managed {
		t.Fatalf("合并后应已接管且不漂移: %+v", state)
	}
	if root := codexEntryT(t).CodexOwned.Root; root[codexModelKey] != "model = \"gpt-5.5\" # daily driver\n" || len(root) != 1 {
		t.Fatalf("只应记下被改写的 model 原行: %q", root)
	}
}

// TestCodexMergeSetsAsideUserCustomTable:用户自己的 [model_providers.custom] 及子表暂时移走,
// 不被我方表吞掉;provider id 仍是 custom。
func TestCodexMergeSetsAsideUserCustomTable(t *testing.T) {
	setTempHome(t)
	userTable := "[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n"
	userHeaders := "[model_providers.custom.http_headers]\nX-Team = \"core\"\n"
	config := "model_provider = \"custom\"\n\n" + userTable + "\n" + userHeaders + "\n[mcp_servers.a]\ncommand = \"a\"\n"
	writeCodexLiveT(t, `{}`, config)
	applyCodexForTest(t)
	got := readCodexConfigT(t)
	if strings.Contains(got, "Mine") || strings.Contains(got, "X-Team") || strings.Count(got, "[model_providers.custom") != 1 {
		t.Fatalf("用户的 custom 表应整张移走: %q", got)
	}
	owned := codexEntryT(t).CodexOwned
	if len(owned.Sections) != 2 || owned.Sections[0].Raw != userTable || owned.Sections[1].Raw != userHeaders {
		t.Fatalf("移走的表应按原字节记下: %+v", owned.Sections)
	}
	if owned.Root[codexModelProviderKey] != "model_provider = \"custom\"\n" {
		t.Fatalf("用户自己的 model_provider = custom 也要记下: %q", owned.Root)
	}
	if !strings.Contains(got, "[mcp_servers.a]\ncommand = \"a\"\n") {
		t.Fatalf("MCP 必须保留: %q", got)
	}
}

// TestCodexMergeFallsBackOnInlineProviders:合并不支持的写法回退整份模板(与旧行为逐字节一致),
// 本会话改为整份快照恢复(codexOwned 置空)。
func TestCodexMergeFallsBackOnInlineProviders(t *testing.T) {
	cases := map[string]string{
		"root_inline_providers": "model_providers = { custom = { name = \"x\" } }\n",
		"root_dotted_providers": "model_providers.custom.name = \"x\"\n",
		"table_inline_custom":   "[model_providers]\ncustom = { name = \"x\", base_url = \"https://x\" }\n",
		"array_tools":           "[[tools.extra]]\nname = \"x\"\n",
		"dotted_managed_key":    "model_provider.name = \"x\"\n",
		"bom":                   "\ufeffmodel = \"gpt-5.5\"\n",
		"toml11_inline_newline": "x = { a = 1,\n b = 2 }\n",
	}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			writeCodexLiveT(t, `{}`, config)
			applyCodexForTest(t)
			if got := readCodexConfigT(t); got != codexConfigForRelay(restoreTestRelay, "") {
				t.Fatalf("不支持的写法必须回退旧模板: %q", got)
			}
			if entry := codexEntryT(t); entry.CodexOwned != nil {
				t.Fatalf("回退后本会话应走整份快照恢复: %+v", entry.CodexOwned)
			}
		})
	}
}

// TestCodexMergeIdempotentAcrossReapply:接管期间重复 Apply 只改我方值,不重复插入、不吞用户内容;
// 推理强度变了只改那一行。
func TestCodexMergeIdempotentAcrossReapply(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexUserConfig)
	applyCodexForTest(t)
	first := readCodexConfigT(t)
	applyCodexForTest(t)
	if again := readCodexConfigT(t); again != first {
		t.Fatalf("重复接管不应改变文件:\n first=%q\n again=%q", first, again)
	}
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "low"}
	if err := Apply(serverconfig.ClientCodex, binding, restoreTestRelay); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(first, "model_reasoning_effort = \"high\"", "model_reasoning_effort = \"low\"", 1)
	if got := readCodexConfigT(t); got != want {
		t.Fatalf("只应改推理强度一行:\n got=%q\nwant=%q", got, want)
	}
}

// TestCodexReapplyAbsorbsUserChanges:接管期间用户改了 model、加了会改变请求的键,
// 再次接管时同样移走,并以最新值记进条目(停用时还原成用户最后的设置)。
func TestCodexReapplyAbsorbsUserChanges(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexUserConfig)
	applyCodexForTest(t)
	live := readCodexConfigT(t)
	live = strings.Replace(live, "model = \"vibeone-main\"\n", "model = \"gpt-5.6\"\nservice_tier = \"fast\"\n", 1)
	writeCodexLiveT(t, `{}`, live)
	applyCodexForTest(t)
	got := readCodexConfigT(t)
	if strings.Contains(got, "service_tier") || strings.Contains(got, "gpt-5.6") || !strings.Contains(got, "vibeone-main") {
		t.Fatalf("再次接管应移走新加的键并写回别名: %q", got)
	}
	root := codexEntryT(t).CodexOwned.Root
	if root[codexModelKey] != "model = \"gpt-5.6\"\n" || root["service_tier"] != "service_tier = \"fast\"\n" {
		t.Fatalf("条目应记下用户最新的值: %q", root)
	}
	if _, recorded := root[codexReasoningEffortKey]; recorded {
		t.Fatalf("本会话写过的推理强度不是用户的值,不得记下: %q", root)
	}
}

// TestApplyCodexKeepsTemplateForLegacySession:旧版本建的条目(没有 codexOwned)在本会话里
// 继续按整份模板写入,停用时整份快照恢复,两边语义一致。
func TestApplyCodexKeepsTemplateForLegacySession(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexUserConfig)
	writeFileT(t, manifestPath(), `{"version":1,"clients":{"codex":{"capturedAt":1,"files":{"codex-auth.json":{"existed":true},"codex-config.toml":{"existed":true}}}}}`)
	writeFileT(t, snapshotFilePath("codex-config.toml"), codexUserConfig)
	writeFileT(t, snapshotFilePath("codex-auth.json"), `{}`)
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, codexConfigForRelay(restoreTestRelay, "high")+"\n[mcp_servers.new]\ncommand = \"n\"\n")
	applyCodexForTest(t)
	if got := readCodexConfigT(t); got != codexConfigForRelay(restoreTestRelay, "") {
		t.Fatalf("旧条目会话必须保持整份模板写入: %q", got)
	}
	data, _ := os.ReadFile(manifestPath())
	if strings.Contains(string(data), "codexOwned") {
		t.Fatalf("旧条目不应被改成合并模式: %s", data)
	}
}

// TestCodexOwnedFieldOmittedForClaude:codexOwned 是可选字段,Claude 条目与旧格式不出现它。
func TestCodexOwnedFieldOmittedForClaude(t *testing.T) {
	encoded, err := json.Marshal(manifestClientState{CapturedAt: 1, Files: map[string]manifestFileState{}})
	if err != nil || strings.Contains(string(encoded), "codexOwned") {
		t.Fatalf("未用到时不得出现 codexOwned: %s err=%v", encoded, err)
	}
}
