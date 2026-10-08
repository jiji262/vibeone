package clients

import (
	"strings"
	"testing"

	"cursor/internal/usage/overlay"
)

// 写法 × 接管期间改动的交叉矩阵(common-mistakes「同一份数据多种表示 × 冲突」):
// 每一格停用后都只能是合法 TOML,且不能留下我方值(回环中继地址、name = "VibeOne"、vibeone- 别名)。

var codexAdversarialOriginals = map[string]string{
	"root_keys":      "model = \"gpt-5.5\"\nmodel_provider = \"openrouter\"\nmodel_reasoning_effort = \"low\"\ndisable_response_storage = true\n\n[model_providers.openrouter]\nbase_url = \"https://or.example/v1\"\n",
	"dotted_neutral": "features.code_mode = true\ntools.web_search = true\nmodel = \"gpt-5.5\"\n\n[features.multi_agent_v2]\nenabled = true\n",
	"tables_neutral": "web_search = \"live\"\n\n[features]\ncode_mode = true\n\n[tools]\nweb_search = true\n",
	"user_custom":    "model_provider = \"custom\"\n\n[model_providers.custom]\nname = \"Mine\"\nbase_url = \"https://mine.example/v1\"\n\n[model_providers.custom.http_headers]\nX = \"1\"\n",
	"comment_only":   "# keep me\n",
	"empty":          "",
	"crlf":           "model = \"gpt-5.5\"\r\n\r\n[mcp_servers.a]\r\ncommand = \"a\"\r\n",
}

var codexAdversarialEdits = map[string]func(string) string{
	"none": func(live string) string { return live },
	"change_model": func(live string) string {
		return strings.Replace(live, "model = \"vibeone-main\"", "model = \"gpt-5.6\"", 1)
	},
	"delete_provider_line": func(live string) string {
		return strings.Replace(live, "model_provider = \"custom\"\n", "", 1)
	},
	"delete_our_table": func(live string) string {
		start := strings.Index(live, "[model_providers.custom]\nname = \"VibeOne\"")
		end := strings.Index(live, "requires_openai_auth = false\n") + len("requires_openai_auth = false\n")
		return live[:start] + live[end:]
	},
	"add_table": func(live string) string { return live + "\n[mcp_servers.new]\ncommand = \"n\"\n" },
	"add_our_subtable": func(live string) string {
		return live + "\n[model_providers.custom.http_headers]\nX = \"2\"\n"
	},
	"readd_features": func(live string) string { return live + "\n[features]\nmemories = true\n" },
	"retarget_ours": func(live string) string {
		return strings.Replace(live, "http://127.0.0.1:18081/codex/v1", "https://elsewhere.example/v1", 1)
	},
	"copy_relay_url": func(live string) string {
		return live + "\n[model_providers.copy]\nbase_url = \"http://127.0.0.1:18081/codex/v1\"\n"
	},
}

func TestCodexRestoreAdversarialMatrix(t *testing.T) {
	for layout, original := range codexAdversarialOriginals {
		for editName, edit := range codexAdversarialEdits {
			t.Run(layout+"/"+editName, func(t *testing.T) {
				setTempHome(t)
				writeCodexLiveT(t, `{}`, original)
				applyCodexForTest(t)
				editCodexLiveT(t, edit)
				got := restoreCodexT(t)
				if err := overlay.ValidateCodexTOML([]byte(got)); err != nil {
					t.Fatalf("停用结果不是合法 TOML: %v\n%s", err, got)
				}
				if strings.Contains(got, "127.0.0.1:18081") || strings.Contains(got, "vibeone-") ||
					strings.Contains(got, "\"VibeOne\"") {
					t.Fatalf("停用后残留我方值:\n%s", got)
				}
				if editName == "none" && got != original {
					t.Fatalf("未改动必须逐字节还原:\n got=%q\nwant=%q", got, original)
				}
			})
		}
	}
}
