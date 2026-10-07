package config

import (
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// 投影后仍为 0 的 token 字段（能力表未收录且用户留空）由渠道解析回落到 runtime 导出的默认值，
// 界面展示的「未收录，用默认值」读的是同一组常量。
func TestResolveModelAdapterChannelFallsBackToRuntimeDefaults(t *testing.T) {
	adapters := []ModelAdapterConfig{
		{ID: "openai-unknown", Type: "openai", ModelID: "llama-3-70b"},
		{ID: "anthropic-unknown", Type: "anthropic", ModelID: "glm-4.6"},
	}
	for _, adapter := range adapters {
		resolved, err := resolveModelAdapterChannel(adapters, adapter.ID)
		if err != nil {
			t.Fatalf("resolve %s: %v", adapter.ID, err)
		}
		if resolved.ContextWindowTokens != legacyruntime.DefaultContextWindowTokens {
			t.Fatalf("%s context = %d, want %d", adapter.ID, resolved.ContextWindowTokens, legacyruntime.DefaultContextWindowTokens)
		}
		if resolved.MaxTokens != legacyruntime.DefaultMaxOutputTokens || resolved.AnthropicMaxTokens != legacyruntime.DefaultMaxOutputTokens {
			t.Fatalf("%s max = %d / %d, want %d", adapter.ID, resolved.MaxTokens, resolved.AnthropicMaxTokens, legacyruntime.DefaultMaxOutputTokens)
		}
	}
}
