package config

import (
	"cursor/internal/modelcaps"
	legacyruntime "cursor/internal/runtime"
)

// TokenLimitSource 标明 Cursor 路径上一个 token 上限取自哪一层。
type TokenLimitSource string

const (
	// TokenLimitSourceUser 表示用户在模型调参里填写的值。
	TokenLimitSourceUser TokenLimitSource = "user"
	// TokenLimitSourceExact 表示能力表按精确模型 ID 收录的值。
	TokenLimitSourceExact TokenLimitSource = "exact"
	// TokenLimitSourceFamily 表示能力表按族群前缀推断的值。
	TokenLimitSourceFamily TokenLimitSource = "family"
	// TokenLimitSourceRuntimeDefault 表示能力表未收录、由渠道解析回落的默认值。
	TokenLimitSourceRuntimeDefault TokenLimitSource = "runtime_default"
)

// ModelTokenLimitQuery 是一条模型的 token 配置，0 或负数表示留空。
// MaxOutputTokens 对 openai 是 maxCompletionTokens，对 anthropic 是 anthropicMaxTokens。
type ModelTokenLimitQuery struct {
	Type                string
	ModelID             string
	ContextWindowTokens int
	MaxOutputTokens     int
}

// ModelTokenLimits 是 Cursor 路径上实际生效的上下文窗口与最大输出，以及各自的来源。
type ModelTokenLimits struct {
	ContextWindowTokens int
	ContextSource       TokenLimitSource
	MaxOutputTokens     int
	MaxOutputSource     TokenLimitSource
	// MatchedKey 是能力表命中的精确 ID 或族群前缀，未收录时为空。
	MatchedKey string
}

type tokenCandidate struct {
	value  int
	source TokenLimitSource
}

// ExplainModelTokenLimits 按「用户填写 → 能力表（精确 / 族前缀）→ 运行时默认」算出生效值，
// 与 EffectiveModelAdapters 投影再经 resolveModelAdapterChannel 解析的结果同口径（有测试逐个比对）。
// 只对 Cursor 路径成立：relay 直通（Claude Code / Codex）用原始 ProviderModelConfig，留空时不封顶。
func ExplainModelTokenLimits(query ModelTokenLimitQuery) ModelTokenLimits {
	resolution := modelcaps.Explain(query.Type, query.ModelID)
	tableSource := TokenLimitSourceFamily
	if resolution.Source == modelcaps.SourceExact {
		tableSource = TokenLimitSourceExact
	}
	limits := ModelTokenLimits{MatchedKey: resolution.MatchedKey}
	limits.ContextWindowTokens, limits.ContextSource = firstPositiveTokenLimit(
		tokenCandidate{query.ContextWindowTokens, TokenLimitSourceUser},
		tokenCandidate{resolution.Capability.ContextWindowTokens, tableSource},
		tokenCandidate{legacyruntime.DefaultContextWindowTokens, TokenLimitSourceRuntimeDefault},
	)
	limits.MaxOutputTokens, limits.MaxOutputSource = firstPositiveTokenLimit(
		tokenCandidate{query.MaxOutputTokens, TokenLimitSourceUser},
		tokenCandidate{resolution.Capability.MaxOutputTokens, tableSource},
		tokenCandidate{legacyruntime.DefaultMaxOutputTokens, TokenLimitSourceRuntimeDefault},
	)
	return limits
}

// firstPositiveTokenLimit 取第一个正值：投影「configured > 0 才用」、解析器「> 0 才覆盖默认」是同一判据。
// 能力表未收录时 token 字段为 0，自然落到运行时默认，不会被标成 family。
func firstPositiveTokenLimit(candidates ...tokenCandidate) (int, TokenLimitSource) {
	for _, candidate := range candidates {
		if candidate.value > 0 {
			return candidate.value, candidate.source
		}
	}
	return 0, TokenLimitSourceRuntimeDefault
}
