package clients

import (
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/usage/overlay"
)

func restoreCodexT(t *testing.T) string {
	t.Helper()
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatalf("restore codex: %v", err)
	}
	return readCodexConfigT(t)
}

func editCodexLiveT(t *testing.T, edit func(string) string) {
	t.Helper()
	path, _ := codexConfigPath()
	writeFileT(t, path, edit(mustReadT(t, path)))
}

// TestCodexRestoreRoundTripBytes 钉住旧行为:接管期间没人改过 config.toml 时,停用后逐字节回到原文;
// 中途改过推理强度(再次接管)也一样。原来没有 config.toml 的,停用后删除。
func TestCodexRestoreRoundTripBytes(t *testing.T) {
	originals := map[string]string{
		"user":           codexUserConfig,
		"neutralized":    codexRequestAffectingConfig,
		"custom_table":   "model_provider = \"custom\"\n\n[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n",
		"no_trailing_nl": "model = \"gpt-5.5\"",
		"crlf":           "model = \"gpt-5.5\"\r\n\r\n[mcp_servers.a]\r\ncommand = \"a\"\r\n",
		"comment_only":   "# nothing here\n",
	}
	for name, original := range originals {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			writeCodexLiveT(t, `{}`, original)
			applyCodexForTest(t)
			if err := Apply(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "low"}, restoreTestRelay); err != nil {
				t.Fatal(err)
			}
			if got := restoreCodexT(t); got != original {
				t.Fatalf("未改动时必须逐字节还原:\n got=%q\nwant=%q", got, original)
			}
		})
	}
	setTempHome(t)
	applyCodexForTest(t)
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatal(err)
	}
	if path, _ := codexConfigPath(); fileExists(path) {
		t.Fatal("原来没有 config.toml 时停用后应删除")
	}
}

// TestCodexRestoreKeepsUserEditsDuringTakeover:接管期间用户新增的 MCP、改过的审批策略保留,
// 我方值撤掉,改写与移走的原字节放回。
func TestCodexRestoreKeepsUserEditsDuringTakeover(t *testing.T) {
	setTempHome(t)
	original := "model = \"gpt-5.5\"\nservice_tier = \"fast\"\napproval_policy = \"on-request\"\n\n" +
		"[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n\n" +
		"[features]\ncode_mode = true\n"
	writeCodexLiveT(t, `{}`, original)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		live = strings.Replace(live, "approval_policy = \"on-request\"", "approval_policy = \"never\"", 1)
		return live + "\n[mcp_servers.new]\ncommand = \"n\"\n"
	})
	got := restoreCodexT(t)
	for _, want := range []string{"model = \"gpt-5.5\"\n", "service_tier = \"fast\"\n", "approval_policy = \"never\"\n",
		"[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n",
		"[features]\ncode_mode = true\n", "[mcp_servers.new]\ncommand = \"n\"\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("恢复结果缺 %q:\n%s", want, got)
		}
	}
	assertNoCodexOurValues(t, got)
	if strings.Contains(got, "model_provider =") || strings.Contains(got, "disable_response_storage") ||
		strings.Contains(got, "model_reasoning_effort") {
		t.Fatalf("原文没有的受管键不得留下: %s", got)
	}
}

func assertNoCodexOurValues(t *testing.T, text string) {
	t.Helper()
	if codexConfigHasOurValues(text) || strings.Contains(text, "vibeone-") {
		t.Fatalf("恢复结果残留我方值:\n%s", text)
	}
	if err := overlay.ValidateCodexTOML([]byte(text)); err != nil {
		t.Fatalf("恢复结果必须是合法 TOML: %v\n%s", err, text)
	}
}

// TestCodexRestorePutsBackLatestSetAside:接管期间用户改的值被再次接管移走后,停用放回的是最新值。
func TestCodexRestorePutsBackLatestSetAside(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, "service_tier = \"flex\"\n")
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string { return "service_tier = \"fast\"\n" + live })
	applyCodexForTest(t)
	if got := restoreCodexT(t); got != "service_tier = \"fast\"\n" {
		t.Fatalf("应放回接管期间最后的设置: %q", got)
	}
}

// TestCodexRestoreKeepsUserChangedManagedKey:接管期间 Codex 的 /model 把 model 与推理强度换掉了,
// 停用保留用户的选择(记为冲突),其余受管键照常撤掉或放回。
func TestCodexRestoreKeepsUserChangedManagedKey(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, "model_provider = \"openrouter\"\nmodel = \"gpt-5.5\"\n\n[model_providers.openrouter]\nbase_url = \"https://or.example/v1\"\n")
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		live = strings.Replace(live, "model = \"vibeone-main\"", "model = \"gpt-5.6\"", 1)
		return strings.Replace(live, "model_reasoning_effort = \"high\"", "model_reasoning_effort = \"medium\"", 1)
	})
	got := restoreCodexT(t)
	want := "model_provider = \"openrouter\"\nmodel = \"gpt-5.6\"\nmodel_reasoning_effort = \"medium\"\n\n" +
		"[model_providers.openrouter]\nbase_url = \"https://or.example/v1\"\n"
	if got != want {
		t.Fatalf("应保留用户改过的受管键:\n got=%q\nwant=%q", got, want)
	}
}

// TestCodexRestoreKeepsUserReaddedNeutralizedKey:接管期间用户重新加了被移走的单值键,保留用户的,原值不再插回;
// 重新建了同名的 [features] 表(例如 Codex 的 /experimental 开关写入)时按键合并:用户的键优先,
// 原表里用户没碰过的键放回——原本的设置不能因为接管期间开了一个新功能就整张丢掉。
func TestCodexRestoreKeepsUserReaddedNeutralizedKey(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, "web_search = \"live\"\n\n[features]\ncode_mode = true\nmemories = true\n")
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		return "web_search = \"disabled\"\n" + live + "\n[features]\nhooks = true\ncode_mode = false\n"
	})
	got := restoreCodexT(t)
	if !strings.Contains(got, "web_search = \"disabled\"") || strings.Contains(got, "\"live\"") {
		t.Fatalf("单值键应保留用户接管期间的设置: %s", got)
	}
	if strings.Count(got, "[features]") != 1 || !strings.Contains(got, "hooks = true") ||
		!strings.Contains(got, "code_mode = false") || strings.Contains(got, "code_mode = true") ||
		!strings.Contains(got, "memories = true") {
		t.Fatalf("[features] 应按键合并,用户的键优先: %s", got)
	}
	assertNoCodexOurValues(t, got)
}

// TestCodexReapplyUnionsNeutralizedTable:接管期间重建的 [features] 在再次接管时被移走,条目里与原表按键合并,
// 停用后两边的键都在、用户的优先。根级点号写法同理。
func TestCodexReapplyUnionsNeutralizedTable(t *testing.T) {
	cases := map[string][2]string{
		"table":  {"[features]\ncode_mode = true\nmemories = true\n", "\n[features]\nhooks = true\ncode_mode = false\n"},
		"dotted": {"features.code_mode = true\nfeatures.memories = true\n", "features.hooks = true\nfeatures.code_mode = false\n"},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			setTempHome(t)
			writeCodexLiveT(t, `{}`, input[0])
			applyCodexForTest(t)
			editCodexLiveT(t, func(live string) string {
				if name == "dotted" {
					return input[1] + live
				}
				return live + input[1]
			})
			applyCodexForTest(t)
			got := restoreCodexT(t)
			for _, want := range []string{"hooks = true", "code_mode = false", "memories = true"} {
				if !strings.Contains(got, want) {
					t.Fatalf("缺 %q:\n%s", want, got)
				}
			}
			if strings.Contains(got, "code_mode = true") {
				t.Fatalf("同名键应以用户接管期间的值为准:\n%s", got)
			}
			assertNoCodexOurValues(t, got)
		})
	}
}

// TestCodexRestoreRejectsLeftoverRelayURL:字段级结果仍残留回环 /codex/v1 地址或别名(原文没有)时,
// 放弃字段级,整份写回快照。
func TestCodexRestoreRejectsLeftoverRelayURL(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexUserConfig)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string {
		return live + "\n[profiles.relay]\nmodel = \"vibeone-main\"\n\n[model_providers.copy]\nbase_url = \"http://127.0.0.1:18081/codex/v1\"\n"
	})
	if got := restoreCodexT(t); got != codexUserConfig {
		t.Fatalf("残留我方值时必须整份写回快照:\n got=%q\nwant=%q", got, codexUserConfig)
	}
}

// TestCodexRestoreFallsBackWhenLiveUnparseable:live 无法严格解析时整份写回快照(旧行为)。
func TestCodexRestoreFallsBackWhenLiveUnparseable(t *testing.T) {
	setTempHome(t)
	writeCodexLiveT(t, `{}`, codexUserConfig)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string { return live + "[broken\n" })
	if got := restoreCodexT(t); got != codexUserConfig {
		t.Fatalf("无法解析时必须整份写回快照: %q", got)
	}
}

// TestCodexRestoreLegacyEntryWholeFile:旧版本建的条目没有 codexOwned,停用整份写回快照,
// 接管期间的修改照旧被覆盖(与旧版本一致)。
func TestCodexRestoreLegacyEntryWholeFile(t *testing.T) {
	setTempHome(t)
	writeFileT(t, manifestPath(), `{"version":1,"clients":{"codex":{"capturedAt":1,"files":{"codex-auth.json":{"existed":true},"codex-config.toml":{"existed":true}}}}}`)
	writeFileT(t, snapshotFilePath("codex-config.toml"), codexUserConfig)
	writeFileT(t, snapshotFilePath("codex-auth.json"), `{}`)
	writeCodexLiveT(t, `{"OPENAI_API_KEY":"vibeone-relay"}`, codexConfigForRelay(restoreTestRelay, "high")+"\n[mcp_servers.new]\ncommand = \"n\"\n")
	if got := restoreCodexT(t); got != codexUserConfig {
		t.Fatalf("旧条目必须整份写回快照: %q", got)
	}
}

// TestCodexRestoreKeepsFileCreatedDuringTakeover:原来没有 config.toml,接管期间用户加了 MCP,
// 停用后保留用户加的内容,只撤掉我方值。
func TestCodexRestoreKeepsFileCreatedDuringTakeover(t *testing.T) {
	setTempHome(t)
	applyCodexForTest(t)
	editCodexLiveT(t, func(live string) string { return live + "\n[mcp_servers.new]\ncommand = \"n\"\n" })
	got := restoreCodexT(t)
	if !strings.Contains(got, "[mcp_servers.new]\ncommand = \"n\"\n") {
		t.Fatalf("接管期间新建的内容应保留: %q", got)
	}
	assertNoCodexOurValues(t, got)
}

// TestCodexSubtablesOfOurTableGoWithIt:接管期间往我方 [model_providers.custom] 下加的子表随我方表一起撤掉,
// 不能把它当成用户的 custom 表,从而把用户原本的 custom 表判成冲突丢掉、留下孤立子表。
func TestCodexSubtablesOfOurTableGoWithIt(t *testing.T) {
	original := "model_provider = \"custom\"\n\n[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n"
	addHeaders := func(live string) string {
		return live + "\n[model_providers.custom.http_headers]\nX-Debug = \"1\"\n"
	}
	t.Run("restore", func(t *testing.T) {
		setTempHome(t)
		writeCodexLiveT(t, `{}`, original)
		applyCodexForTest(t)
		editCodexLiveT(t, addHeaders)
		got := restoreCodexT(t)
		if !strings.Contains(got, "name = \"Mine\"") || strings.Contains(got, "X-Debug") {
			t.Fatalf("应放回用户原本的 custom 表并撤掉我方表的子表:\n%s", got)
		}
		assertNoCodexOurValues(t, got)
	})
	t.Run("reapply", func(t *testing.T) {
		setTempHome(t)
		writeCodexLiveT(t, `{}`, original)
		applyCodexForTest(t)
		editCodexLiveT(t, addHeaders)
		applyCodexForTest(t)
		if live := readCodexConfigT(t); strings.Contains(live, "X-Debug") {
			t.Fatalf("再次接管应撤掉我方表的子表: %s", live)
		}
		if sections := codexEntryT(t).CodexOwned.Sections; len(sections) != 1 {
			t.Fatalf("我方表的子表不是用户的原字节,不得记下: %+v", sections)
		}
		if got := restoreCodexT(t); got != original {
			t.Fatalf("应逐字节还原: %q", got)
		}
	})
}
