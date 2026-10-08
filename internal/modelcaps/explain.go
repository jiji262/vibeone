package modelcaps

import "strings"

// Source 标明能力值来自「精确 ID → 族群前缀 → 未知」三级查找的哪一级。
type Source string

const (
	// SourceExact 表示命中精确 ID 表。
	SourceExact Source = "exact"
	// SourceFamily 表示按族群前缀推断（最长前缀优先）。
	SourceFamily Source = "family"
	// SourceUnknown 表示未收录，Capability 的 token 字段为零值。
	SourceUnknown Source = "unknown"
)

// Resolution 是一次能力查找的结果与出处。
type Resolution struct {
	Capability Capability
	Source     Source
	// MatchedKey 是命中的精确 ID（已归一成小写）或族群前缀，未收录时为空。
	MatchedKey string
}

// Explain 返回指定 provider 下模型 ID 的内置能力与出处。
// Lookup 只是取它的 Capability，两者共用这一套解析，返回值与改造前的 Lookup 逐字段一致。
func Explain(providerType string, modelID string) Resolution {
	unknown := Resolution{Source: SourceUnknown}
	id := normalizeModelID(modelID)
	if id == "" {
		return unknown
	}
	switch normalizeProviderType(providerType) {
	case "anthropic":
		resolution := explainIn(anthropicExact, anthropicPrefixes, id)
		if resolution.Capability != (Capability{}) {
			resolution.Capability.PromptCache = anthropicPromptCache
		}
		return resolution
	case "openai":
		resolution := explainIn(openAIExact, openAIPrefixes, id)
		matched := resolution.Capability != (Capability{})
		resolution.Capability.PromptCache = openAIPromptCacheFor(id, matched)
		return resolution
	default:
		return unknown
	}
}

// openAIPromptCacheFor：GPT-5.6 及更新的模型一律有显式断点能力（含未收录的 gpt-6 等）；
// 其余模型只有收录了才给旧版隐式缓存能力，未收录保持零值。
func openAIPromptCacheFor(modelID string, matched bool) PromptCacheCapability {
	if isOpenAIGPT56OrNewer(modelID) {
		return openAIGPT56PromptCache
	}
	if matched {
		return openAILegacyPromptCache
	}
	return PromptCacheCapability{}
}

// explainIn 先查精确表，再按最长前缀匹配族群表；都没命中返回 SourceUnknown。
func explainIn(exact map[string]Capability, prefixes []prefixRule, modelID string) Resolution {
	if capability, ok := exact[modelID]; ok {
		return Resolution{Capability: capability, Source: SourceExact, MatchedKey: modelID}
	}
	best := Resolution{Source: SourceUnknown}
	for _, rule := range prefixes {
		if !strings.HasPrefix(modelID, rule.Prefix) || len(rule.Prefix) <= len(best.MatchedKey) {
			continue
		}
		best = Resolution{Capability: rule.Capability, Source: SourceFamily, MatchedKey: rule.Prefix}
	}
	return best
}
