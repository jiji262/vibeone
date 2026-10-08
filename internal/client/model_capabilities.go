package client

import serverconfig "cursor/internal/backend/server/config"

// ModelCapabilityQuery 是界面要解析的一条模型，0 表示留空。
type ModelCapabilityQuery struct {
	Type                string `json:"type"`
	ModelID             string `json:"modelID"`
	ContextWindowTokens int    `json:"contextWindowTokens,omitempty"`
	// MaxTokens 对 openai 是 maxCompletionTokens，对 anthropic 是 anthropicMaxTokens。
	MaxTokens int `json:"maxTokens,omitempty"`
}

// ModelCapabilityView 是 Cursor 路径上的生效值与来源。
// 来源四选一：user / exact / family / runtime_default。
type ModelCapabilityView struct {
	EffectiveContextWindow int    `json:"effectiveContextWindow"`
	EffectiveMaxOutput     int    `json:"effectiveMaxOutput"`
	ContextSource          string `json:"contextSource"`
	MaxOutputSource        string `json:"maxOutputSource"`
	MatchedKey             string `json:"matchedKey,omitempty"`
}

// ResolveModelCapabilities 批量算出上下文窗口与最大输出在 Cursor 路径上的生效值与来源。
// 纯函数：不做 IO、不读写配置；结果与 queries 一一对应、顺序相同。
// 计算交给 serverconfig.ExplainModelTokenLimits，与投影、渠道解析同一套规则。
func (*ProxyService) ResolveModelCapabilities(queries []ModelCapabilityQuery) []ModelCapabilityView {
	views := make([]ModelCapabilityView, 0, len(queries))
	for _, query := range queries {
		limits := serverconfig.ExplainModelTokenLimits(serverconfig.ModelTokenLimitQuery{
			Type:                query.Type,
			ModelID:             query.ModelID,
			ContextWindowTokens: query.ContextWindowTokens,
			MaxOutputTokens:     query.MaxTokens,
		})
		views = append(views, ModelCapabilityView{
			EffectiveContextWindow: limits.ContextWindowTokens,
			EffectiveMaxOutput:     limits.MaxOutputTokens,
			ContextSource:          string(limits.ContextSource),
			MaxOutputSource:        string(limits.MaxOutputSource),
			MatchedKey:             limits.MatchedKey,
		})
	}
	return views
}
