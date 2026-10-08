package client

import (
	"reflect"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// 优先级：用户填写 > 能力表精确 ID > 族前缀 > 运行时默认；结果与入参一一对应、顺序不变。
func TestResolveModelCapabilitiesLayering(t *testing.T) {
	queries := []ModelCapabilityQuery{
		{Type: "anthropic", ModelID: "claude-3-5-sonnet-20241022", ContextWindowTokens: 150_000, MaxTokens: 4_000},
		{Type: "anthropic", ModelID: "claude-3-5-sonnet-20241022"},
		{Type: "openai", ModelID: "gpt-5.6-sol"},
		{Type: "openai", ModelID: "llama-3-70b"},
	}
	want := []ModelCapabilityView{
		{EffectiveContextWindow: 150_000, EffectiveMaxOutput: 4_000, ContextSource: "user", MaxOutputSource: "user", MatchedKey: "claude-3-5-sonnet-20241022"},
		{EffectiveContextWindow: 200_000, EffectiveMaxOutput: 8_192, ContextSource: "exact", MaxOutputSource: "exact", MatchedKey: "claude-3-5-sonnet-20241022"},
		{EffectiveContextWindow: 400_000, EffectiveMaxOutput: 128_000, ContextSource: "family", MaxOutputSource: "family", MatchedKey: "gpt-5"},
		{EffectiveContextWindow: 200_000, EffectiveMaxOutput: 65_536, ContextSource: "runtime_default", MaxOutputSource: "runtime_default"},
	}
	got := (&ProxyService{}).ResolveModelCapabilities(queries)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("views =\n%+v\nwant\n%+v", got, want)
	}
}

// 未收录且留空时取 runtime 导出的默认值，client 不另写一份数字。
func TestResolveModelCapabilitiesUsesRuntimeDefaults(t *testing.T) {
	for _, providerType := range []string{"openai", "anthropic"} {
		views := (&ProxyService{}).ResolveModelCapabilities([]ModelCapabilityQuery{{Type: providerType, ModelID: "unlisted-model"}})
		if len(views) != 1 {
			t.Fatalf("%s: views = %d, want 1", providerType, len(views))
		}
		view := views[0]
		if view.EffectiveContextWindow != legacyruntime.DefaultContextWindowTokens || view.EffectiveMaxOutput != legacyruntime.DefaultMaxOutputTokens {
			t.Fatalf("%s: view = %+v, want runtime defaults", providerType, view)
		}
	}
}

// 空入参返回空切片（前端拿到 [] 而不是 null）。
func TestResolveModelCapabilitiesEmptyInput(t *testing.T) {
	views := (&ProxyService{}).ResolveModelCapabilities(nil)
	if views == nil || len(views) != 0 {
		t.Fatalf("views = %#v, want empty non-nil slice", views)
	}
}
