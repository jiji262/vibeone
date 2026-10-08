package clients

import (
	"slices"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

const codexOpenRouterConfig = "model_provider = \"openrouter\"\nmodel = \"gpt-5.5\"\n\n" +
	"[model_providers.openrouter]\nbase_url = \"https://or.example/v1\"\n"

// prepareCodexModelEdit 接管后模拟 Codex 的 /model 把 model 与推理强度换掉。
func prepareCodexModelEdit(t *testing.T, original string) {
	t.Helper()
	setTempHome(t)
	writeCodexLiveT(t, `{}`, original)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		live = strings.Replace(live, "model = \"vibeone-main\"", "model = \"gpt-5.6\"", 1)
		return strings.Replace(live, "model_reasoning_effort = \"high\"", "model_reasoning_effort = \"medium\"", 1)
	})
}

// TestCodexDefaultPolicyReportsChangedManagedKeys 钉住旧行为:默认策略的恢复结果与旧版逐字节一致,
// 预演与恢复给出同一份保留项(原文没有推理强度,用户接管期间设了它,同样算外部修改)。
func TestCodexDefaultPolicyReportsChangedManagedKeys(t *testing.T) {
	prepareCodexModelEdit(t, codexOpenRouterConfig)
	preview, err := RestoreConflicts(serverconfig.ClientCodex)
	if err != nil {
		t.Fatal(err)
	}
	summary := restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreKeepExternal)
	want := "model_provider = \"openrouter\"\nmodel = \"gpt-5.6\"\nmodel_reasoning_effort = \"medium\"\n\n" +
		"[model_providers.openrouter]\nbase_url = \"https://or.example/v1\"\n"
	if got := readCodexConfigT(t); got != want {
		t.Fatalf("默认策略的结果必须与旧版一致:\n got=%q\nwant=%q", got, want)
	}
	wantKept := []string{codexModelKey, codexReasoningEffortKey}
	if !slices.Equal(summary.KeptExternalKeys, wantKept) || !slices.Equal(preview, wantKept) || summary.Mode != RestoreModeField {
		t.Fatalf("保留项不对: summary=%+v preview=%q", summary, preview)
	}
}

// TestCodexSnapshotPolicyRevertsUserChangedManagedKey:「恢复接管前的值」把改过的受管键换回原行,
// 原文没有的删掉,结果回到接管前的原文。
func TestCodexSnapshotPolicyRevertsUserChangedManagedKey(t *testing.T) {
	prepareCodexModelEdit(t, codexOpenRouterConfig)
	summary := restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreSnapshotValues)
	if got := readCodexConfigT(t); got != codexOpenRouterConfig {
		t.Fatalf("应回到接管前的原文:\n got=%q\nwant=%q", got, codexOpenRouterConfig)
	}
	if len(summary.KeptExternalKeys) != 0 || !slices.Contains(summary.RestoredKeys, codexModelKey) {
		t.Fatalf("摘要不对: %+v", summary)
	}
}

// TestCodexSnapshotPolicyKeepsMCPAddedDuringTakeover:换回受管键时,接管期间新增的 MCP 与改过的审批策略照样保留。
func TestCodexSnapshotPolicyKeepsMCPAddedDuringTakeover(t *testing.T) {
	prepareCodexModelEdit(t, codexUserConfig)
	editCodexLiveT(t, func(live string) string {
		live = strings.Replace(live, "approval_policy = \"on-request\"", "approval_policy = \"never\"", 1)
		return live + "\n[mcp_servers.new]\ncommand = \"n\"\n"
	})
	summary := restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreSnapshotValues)
	got := readCodexConfigT(t)
	for _, want := range []string{"model = \"gpt-5.5\" # daily driver\n", "approval_policy = \"never\"\n", "[mcp_servers.new]\ncommand = \"n\"\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("恢复结果缺 %q:\n%s", want, got)
		}
	}
	assertNoCodexOurValues(t, got)
	if strings.Contains(got, "model_reasoning_effort = \"medium\"") {
		t.Fatalf("原文根部没有的推理强度应删掉:\n%s", got)
	}
	if !slices.Equal(summary.PreservedEdits, []string{"approval_policy", "mcp_servers.new"}) {
		t.Fatalf("保留的修改应列出审批策略与新 MCP: %+v", summary)
	}
}

// TestCodexSnapshotPolicyRevertsReaddedNeutralizedKey:接管期间重新加回的单值中和键,默认保留用户的并记为保留项,
// 「恢复接管前的值」换回原行。两种策略都必须是字段级:接管期间新增的 MCP 照样保留,
// 不能靠「结果校验不过 → 整份回退」碰巧写出原文。
func TestCodexSnapshotPolicyRevertsReaddedNeutralizedKey(t *testing.T) {
	const original = "web_search = \"live\"\napproval_policy = \"never\"\n"
	readd := func(live string) string { return "web_search = \"disabled\"\n" + live + codexNewMCPSection }
	setTempHome(t)
	writeCodexLiveT(t, `{}`, original)
	applyCodexForTest(t)
	editCodexLiveT(t, readd)
	summary := restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreKeepExternal)
	if got := readCodexConfigT(t); !strings.Contains(got, "\"disabled\"") || !slices.Equal(summary.KeptExternalKeys, []string{"web_search"}) {
		t.Fatalf("默认应保留用户加回的值: %+v\n%s", summary, got)
	}
	assertCodexFieldRestoreKeptMCP(t, summary)
	setTempHome(t)
	writeCodexLiveT(t, `{}`, original)
	applyCodexForTest(t)
	editCodexLiveT(t, readd)
	summary = restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreSnapshotValues)
	got := readCodexConfigT(t)
	if strings.Contains(got, "\"disabled\"") || !strings.Contains(got, "web_search = \"live\"\n") || len(summary.KeptExternalKeys) != 0 {
		t.Fatalf("应换回原值: %+v\n%s", summary, got)
	}
	assertNoCodexOurValues(t, got)
	assertCodexFieldRestoreKeptMCP(t, summary)
}

// TestCodexSnapshotPolicyRevertsUserCustomTable:接管期间我方表被换成别的 [model_providers.custom],
// 默认保留它;「恢复接管前的值」撤掉它,放回原来那张。同时新增的 MCP 两种策略下都保留(字段级,不整份回退)。
func TestCodexSnapshotPolicyRevertsUserCustomTable(t *testing.T) {
	const original = "model_provider = \"custom\"\n\n[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n"
	replace := func(live string) string {
		start := strings.Index(live, "[model_providers.custom]")
		return live[:start] + "[model_providers.custom]\nname = \"Other\"\nbase_url = \"https://other.example/v1\"\n" + codexNewMCPSection
	}
	for policy, want := range map[RestorePolicy]string{RestoreKeepExternal: "Other", RestoreSnapshotValues: "Mine"} {
		setTempHome(t)
		writeCodexLiveT(t, `{}`, original)
		applyCodexForTest(t)
		editCodexLiveT(t, replace)
		summary := restoreWithPolicyT(t, serverconfig.ClientCodex, policy)
		got := readCodexConfigT(t)
		if strings.Count(got, "[model_providers.custom]") != 1 || !strings.Contains(got, "name = \""+want+"\"") {
			t.Fatalf("policy=%s 应留下 %s 表:\n%s", policy, want, got)
		}
		assertNoCodexOurValues(t, got)
		if keptCustom := slices.Contains(summary.KeptExternalKeys, "model_providers.custom"); keptCustom != (policy == RestoreKeepExternal) {
			t.Fatalf("policy=%s 保留项不对: %+v", policy, summary)
		}
		assertCodexFieldRestoreKeptMCP(t, summary)
	}
}

// codexNewMCPSection 是接管期间与受管项无关的一处修改(新增 MCP),字段级恢复必须原样保留。
const codexNewMCPSection = "\n[mcp_servers.new]\ncommand = \"n\"\n"

// assertCodexFieldRestoreKeptMCP:恢复走字段级,接管期间新增的 MCP 留在结果里并记为保留的修改。
func assertCodexFieldRestoreKeptMCP(t *testing.T, summary RestoreSummary) {
	t.Helper()
	got := readCodexConfigT(t)
	if summary.Mode != RestoreModeField || !strings.Contains(got, "[mcp_servers.new]\ncommand = \"n\"\n") {
		t.Fatalf("应按字段恢复并保留接管期间新增的 MCP: %+v\n%s", summary, got)
	}
	if !slices.Contains(summary.PreservedEdits, "mcp_servers.new") {
		t.Fatalf("保留的修改应列出新 MCP: %+v", summary)
	}
}

// TestCodexRestoreSummaryWholeFileForTemplateSession:不支持合并的写法回退整份模板的会话,恢复整份写回,摘要如实标出。
func TestCodexRestoreSummaryWholeFileForTemplateSession(t *testing.T) {
	setTempHome(t)
	const original = "model_providers = { mine = { base_url = \"https://m.example\" } }\n"
	writeCodexLiveT(t, `{}`, original)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string { return live + "\n[mcp_servers.new]\ncommand = \"n\"\n" })
	summary := restoreWithPolicyT(t, serverconfig.ClientCodex, RestoreKeepExternal)
	if got := readCodexConfigT(t); got != original || summary.Mode != RestoreModeWholeFile || len(summary.BackupFiles) != 2 {
		t.Fatalf("应整份写回并如实标出: %+v\n%s", summary, got)
	}
}
