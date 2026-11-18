package codex

import (
	"encoding/json"
	"math"

	"cursor/internal/usage"
)

type tokenCounts struct {
	InputTokens          int64 `json:"input_tokens"`
	CachedInputTokens    int64 `json:"cached_input_tokens"`
	CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
	ReasoningTokens      int64 `json:"reasoning_output_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
}

type tokenInfo struct {
	Total *tokenCounts `json:"total_token_usage"`
	Last  *tokenCounts `json:"last_token_usage"`
	Model string       `json:"model"`
}

type tokenPayload struct {
	Type        string    `json:"type"`
	UsageRecord bool      `json:"usage_record"`
	Info        tokenInfo `json:"info"`
	Model       string    `json:"model"`
}

type tokenTotals struct {
	InputNonCached     int64 `json:"inputNonCached"`
	InputCacheRead     int64 `json:"inputCacheRead"`
	OutputNonReasoning int64 `json:"outputNonReasoning"`
	OutputReasoning    int64 `json:"outputReasoning"`
}

func decodeTokenPayload(raw json.RawMessage) (tokenPayload, bool) {
	var payload tokenPayload
	if json.Unmarshal(raw, &payload) != nil || payload.Type != "token_count" {
		return tokenPayload{}, false
	}
	return payload, true
}

func selectCounts(info tokenInfo, previous *tokenCounts) (*tokenCounts, bool) {
	duplicate := samePositiveCounts(info.Total, previous)
	if info.Last != nil {
		return copyCounts(info.Last), duplicate
	}
	if info.Total == nil {
		return nil, duplicate
	}
	if previous == nil {
		return copyCounts(info.Total), duplicate
	}
	delta := subtractCounts(info.Total, previous)
	if !billableCountsPositive(delta) {
		return nil, true
	}
	return delta, duplicate
}

func samePositiveTotal(current, previous *tokenCounts) bool {
	return samePositiveCounts(current, previous)
}

func sameRequestUsage(left, right *tokenCounts) bool {
	if left == nil || right == nil {
		return false
	}
	return normalizeCounts(left) == normalizeCounts(right)
}

func samePositiveCounts(current, previous *tokenCounts) bool {
	if current == nil || previous == nil || !countsPositive(current) {
		return false
	}
	return *current == *previous
}

func countsPositive(value *tokenCounts) bool {
	return value.InputTokens > 0 || value.CachedInputTokens > 0 || value.CacheReadInputTokens > 0 ||
		value.OutputTokens > 0 || value.ReasoningTokens > 0 || value.TotalTokens > 0
}

func billableCountsPositive(value *tokenCounts) bool {
	return value.InputTokens > 0 || value.CachedInputTokens > 0 || value.CacheReadInputTokens > 0 ||
		value.OutputTokens > 0 || value.ReasoningTokens > 0
}

func subtractCounts(current, previous *tokenCounts) *tokenCounts {
	return &tokenCounts{
		InputTokens:          nonnegativeDelta(current.InputTokens, previous.InputTokens),
		CachedInputTokens:    nonnegativeDelta(current.CachedInputTokens, previous.CachedInputTokens),
		CacheReadInputTokens: nonnegativeDelta(current.CacheReadInputTokens, previous.CacheReadInputTokens),
		OutputTokens:         nonnegativeDelta(current.OutputTokens, previous.OutputTokens),
		ReasoningTokens:      nonnegativeDelta(current.ReasoningTokens, previous.ReasoningTokens),
		TotalTokens:          nonnegativeDelta(current.TotalTokens, previous.TotalTokens),
	}
}

func nonnegativeDelta(current, previous int64) int64 {
	current, previous = maxZero(current), maxZero(previous)
	if current <= previous {
		return 0
	}
	return current - previous
}

func normalizeCounts(counts *tokenCounts) tokenTotals {
	input := maxZero(counts.InputTokens)
	cached := maxZero(counts.CachedInputTokens)
	if cached == 0 {
		cached = maxZero(counts.CacheReadInputTokens)
	}
	cached = minInt64(cached, input)
	output := maxZero(counts.OutputTokens)
	reasoning := minInt64(maxZero(counts.ReasoningTokens), output)
	return tokenTotals{
		InputNonCached: input - cached, InputCacheRead: cached,
		OutputNonReasoning: output - reasoning, OutputReasoning: reasoning,
	}
}

func (totals *tokenTotals) add(item tokenTotals) bool {
	input, ok := checkedTokenAdd(totals.InputNonCached, item.InputNonCached)
	cache, cacheOK := checkedTokenAdd(totals.InputCacheRead, item.InputCacheRead)
	output, outputOK := checkedTokenAdd(totals.OutputNonReasoning, item.OutputNonReasoning)
	reasoning, reasoningOK := checkedTokenAdd(totals.OutputReasoning, item.OutputReasoning)
	if !ok || !cacheOK || !outputOK || !reasoningOK {
		return false
	}
	*totals = tokenTotals{
		InputNonCached: input, InputCacheRead: cache,
		OutputNonReasoning: output, OutputReasoning: reasoning,
	}
	return true
}

func checkedTokenAdd(left, right int64) (int64, bool) {
	if left < 0 || right < 0 || left > math.MaxInt64-right {
		return 0, false
	}
	return left + right, true
}

func (totals tokenTotals) usage() usage.TokenUsage {
	return usage.TokenUsage{
		InputNonCached: usage.Int64(totals.InputNonCached), InputCacheRead: usage.Int64(totals.InputCacheRead),
		// token_count 穷举了全部 input 分量,协议里没有 cache-write 概念(OpenAI 的自动
		// 缓存不单独计写入)。留 nil 等于说"采不到",而定价的保守规则遇到「费率存在但
		// token 未知」会整条拒绝——gpt-5.6-* 带 cacheWrite 费率,于是全部 Codex 尝试
		// 都不可定价。这里是已知的 0,不是未知。TTL 分量保持 nil:ValidateTokenUsage
		// 规定 generic 与 TTL 两种表示互斥,OpenAI 用 generic。
		InputCacheWrite:    usage.Int64(0),
		OutputNonReasoning: usage.Int64(totals.OutputNonReasoning), OutputReasoning: usage.Int64(totals.OutputReasoning),
	}
}

func copyCounts(value *tokenCounts) *tokenCounts {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func maxZero(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

func minInt64(left, right int64) int64 {
	if left < right {
		return left
	}
	return right
}
