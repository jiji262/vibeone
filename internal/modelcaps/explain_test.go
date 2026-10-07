package modelcaps

import (
	"strings"
	"testing"
)

// legacyLookup 是 Lookup 改走 Explain 之前的原样实现（冻结副本），只给黄金测试做对照。
// 所有留空 token 字段的用户都经它拿 max_tokens、1M beta 与 prompt cache 能力，重构不得改变任何返回值。
func legacyLookup(providerType string, modelID string) Capability {
	id := normalizeModelID(modelID)
	if id == "" {
		return Capability{}
	}
	switch normalizeProviderType(providerType) {
	case "anthropic":
		capability := legacyLookupIn(anthropicExact, anthropicPrefixes, id)
		if capability != (Capability{}) {
			capability.PromptCache = anthropicPromptCache
		}
		return capability
	case "openai":
		capability := legacyLookupIn(openAIExact, openAIPrefixes, id)
		if capability == (Capability{}) {
			if isOpenAIGPT56OrNewer(id) {
				capability.PromptCache = openAIGPT56PromptCache
			}
			return capability
		}
		if isOpenAIGPT56OrNewer(id) {
			capability.PromptCache = openAIGPT56PromptCache
		} else {
			capability.PromptCache = openAILegacyPromptCache
		}
		return capability
	default:
		return Capability{}
	}
}

func legacyLookupIn(exact map[string]Capability, prefixes []prefixRule, modelID string) Capability {
	if capability, ok := exact[modelID]; ok {
		return capability
	}
	best := Capability{}
	bestPrefixLen := 0
	for _, rule := range prefixes {
		if !strings.HasPrefix(modelID, rule.Prefix) {
			continue
		}
		if len(rule.Prefix) <= bestPrefixLen {
			continue
		}
		best = rule.Capability
		bestPrefixLen = len(rule.Prefix)
	}
	return best
}

// goldenModelIDs 覆盖两张精确表与两张前缀表的全部键（含大小写、空白、族前缀后缀变体），再加若干未收录 ID。
func goldenModelIDs() []string {
	ids := []string{"", "   ", "llama-3-70b", "gemini-2.5-pro", "gpt-5.6-sol", "gpt-5.7", "gpt-6", "gpt-6.1-preview",
		"gpt-5.5", "gpt-4", "o1", "claude", "claude-fable-5", "deepseek-chat", "glm-4.6", "kimi-k2"}
	for _, table := range []map[string]Capability{anthropicExact, openAIExact} {
		for key := range table {
			ids = append(ids, key, strings.ToUpper(key), "  "+key+"  ", key+"-custom")
		}
	}
	for _, rules := range [][]prefixRule{anthropicPrefixes, openAIPrefixes} {
		for _, rule := range rules {
			ids = append(ids, rule.Prefix, rule.Prefix+"5", rule.Prefix+"5.6-sol", strings.ToUpper(rule.Prefix)+"x")
		}
	}
	return ids
}

func TestExplainMatchesLookupForAllTableKeys(t *testing.T) {
	providerTypes := []string{"anthropic", "openai", " OpenAI ", "ANTHROPIC", "gemini", ""}
	for _, providerType := range providerTypes {
		for _, modelID := range goldenModelIDs() {
			want := legacyLookup(providerType, modelID)
			if got := Lookup(providerType, modelID); got != want {
				t.Fatalf("Lookup(%q, %q) = %+v, want %+v", providerType, modelID, got, want)
			}
			if got := Explain(providerType, modelID).Capability; got != want {
				t.Fatalf("Explain(%q, %q).Capability = %+v, want %+v", providerType, modelID, got, want)
			}
		}
	}
}

func TestExplainReportsSource(t *testing.T) {
	cases := []struct {
		providerType string
		modelID      string
		source       Source
		matchedKey   string
	}{
		{"anthropic", "claude-3-5-sonnet-20241022", SourceExact, "claude-3-5-sonnet-20241022"},
		{"anthropic", "  Claude-Opus-4-5-20251101 ", SourceExact, "claude-opus-4-5-20251101"},
		{"openai", "gpt-4.1", SourceExact, "gpt-4.1"},
		{"anthropic", "claude-sonnet-5", SourceFamily, "claude-sonnet-"},
		{"anthropic", "claude-fable-5", SourceFamily, "claude-"},
		{"openai", "gpt-5.6-sol", SourceFamily, "gpt-5"},
		{"openai", "gpt-4.1-custom", SourceFamily, "gpt-4.1"},
		{"openai", "gpt-6", SourceUnknown, ""},
		{"openai", "llama-3-70b", SourceUnknown, ""},
		{"anthropic", "   ", SourceUnknown, ""},
		{"gemini", "gemini-2.5-pro", SourceUnknown, ""},
		{"anthropic", "gpt-4.1", SourceUnknown, ""},
	}
	for _, testCase := range cases {
		got := Explain(testCase.providerType, testCase.modelID)
		if got.Source != testCase.source || got.MatchedKey != testCase.matchedKey {
			t.Fatalf("Explain(%q, %q) = (%q, %q), want (%q, %q)", testCase.providerType, testCase.modelID,
				got.Source, got.MatchedKey, testCase.source, testCase.matchedKey)
		}
	}
}
