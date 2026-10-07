package config

import (
	"fmt"
	"testing"
)

// cursorChannelTokenLimits 走一遍真实的 Cursor 路径：Provider 投影（EffectiveModelAdapters）
// 再经渠道解析（resolveModelAdapterChannel）取上下文窗口与按协议生效的最大输出。
func cursorChannelTokenLimits(t *testing.T, query ModelTokenLimitQuery) (int, int) {
	t.Helper()
	model := ProviderModelConfig{ModelID: query.ModelID, Enabled: true, ContextWindowTokens: query.ContextWindowTokens}
	if query.Type == "anthropic" {
		model.AnthropicMaxTokens = query.MaxOutputTokens
	} else {
		model.MaxCompletionTokens = query.MaxOutputTokens
	}
	providers := []ProviderConfig{{
		DisplayName: "Limits", Type: query.Type, BaseURL: "https://limits.example.test/v1",
		APIKey: "sk-limits", Models: []ProviderModelConfig{model},
	}}
	adapters, err := EffectiveModelAdapters(providers)
	if err != nil || len(adapters) != 1 {
		t.Fatalf("project %+v: adapters=%d err=%v", query, len(adapters), err)
	}
	channel, err := resolveModelAdapterChannel(adapters, adapters[0].ID)
	if err != nil {
		t.Fatalf("resolve %+v: %v", query, err)
	}
	if query.Type == "anthropic" {
		return channel.ContextWindowTokens, channel.AnthropicMaxTokens
	}
	return channel.ContextWindowTokens, channel.MaxTokens
}

// 界面展示的「实际生效值」必须与 Cursor 路径真正用到的值逐个相等：
// 覆盖精确表、族前缀、未收录三类模型 × 留空 / 只填一项 / 都填 / 负数。
func TestExplainModelTokenLimitsMatchesCursorChannel(t *testing.T) {
	modelIDs := map[string][]string{
		"anthropic": {"claude-3-5-sonnet-20241022", "claude-sonnet-4-5-20250929", "claude-opus-5", "claude-fable-5", "glm-4.6", " Claude-Haiku-4-5-20251001 "},
		"openai":    {"gpt-4.1", "gpt-5-codex", "gpt-5.6-sol", "gpt-4o-2024", "o3-pro", "gpt-6", "llama-3-70b", "deepseek-chat"},
	}
	configured := [][2]int{{0, 0}, {1_000_000, 0}, {0, 12_345}, {64_000, 8_000}, {-5, -1}}
	for providerType, ids := range modelIDs {
		for _, modelID := range ids {
			for _, values := range configured {
				query := ModelTokenLimitQuery{Type: providerType, ModelID: modelID, ContextWindowTokens: values[0], MaxOutputTokens: values[1]}
				wantContext, wantMax := cursorChannelTokenLimits(t, query)
				got := ExplainModelTokenLimits(query)
				if got.ContextWindowTokens != wantContext || got.MaxOutputTokens != wantMax {
					t.Fatalf("%+v: explain = (%d, %d), cursor channel = (%d, %d)", query,
						got.ContextWindowTokens, got.MaxOutputTokens, wantContext, wantMax)
				}
			}
		}
	}
}

func TestExplainModelTokenLimitsReportsLayer(t *testing.T) {
	cases := []struct {
		query                    ModelTokenLimitQuery
		contextSource, maxSource TokenLimitSource
		matchedKey               string
	}{
		{ModelTokenLimitQuery{Type: "anthropic", ModelID: "claude-3-5-sonnet-20241022"}, TokenLimitSourceExact, TokenLimitSourceExact, "claude-3-5-sonnet-20241022"},
		{ModelTokenLimitQuery{Type: "openai", ModelID: "gpt-5.6-sol"}, TokenLimitSourceFamily, TokenLimitSourceFamily, "gpt-5"},
		{ModelTokenLimitQuery{Type: "openai", ModelID: "gpt-6"}, TokenLimitSourceRuntimeDefault, TokenLimitSourceRuntimeDefault, ""},
		{ModelTokenLimitQuery{Type: "openai", ModelID: "gpt-4.1", ContextWindowTokens: 50_000}, TokenLimitSourceUser, TokenLimitSourceExact, "gpt-4.1"},
		{ModelTokenLimitQuery{Type: "anthropic", ModelID: "glm-4.6", MaxOutputTokens: 4_096}, TokenLimitSourceRuntimeDefault, TokenLimitSourceUser, ""},
	}
	for _, testCase := range cases {
		got := ExplainModelTokenLimits(testCase.query)
		summary := fmt.Sprintf("(%s, %s, %q)", got.ContextSource, got.MaxOutputSource, got.MatchedKey)
		want := fmt.Sprintf("(%s, %s, %q)", testCase.contextSource, testCase.maxSource, testCase.matchedKey)
		if summary != want {
			t.Fatalf("%+v: sources = %s, want %s", testCase.query, summary, want)
		}
	}
}
