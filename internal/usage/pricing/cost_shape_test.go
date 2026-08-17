package pricing_test

import (
	"testing"

	"cursor/internal/usage/pricing"
)

// 真机事故(2026-08-16):claude-code 的 JSONL 结构上没有 reasoning 输出拆分
// (output_tokens 即全部输出,与 reasoning 同价),缓存写分桶齐全时也没有
// "unclassified" 字段——但 Estimate 把这些 nil 当"未知量"一票否决,
// 两万多条 anthropic attempts 全部 canonical_usage_unknown,费用恒为空。
// 契约:同价维度的结构性缺失按零处理,不影响可精确计算的费用。
func TestClaudeCodeShapePricesExactly(t *testing.T) {
	catalog := loadCatalog(t)
	// 与真机 network_attempts 逐字段一致的形态:generic cacheWrite 与
	// OutputReasoning、UnclassifiedCacheWriteTokens 为 nil,其余已知。
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		At: catalogDate, Usage: pricing.TokenBreakdown{
			InputNonCached: tokens(1_000_000), CacheRead: tokens(2_000_000),
			CacheWrite5m: tokens(1_000_000), CacheWrite1h: tokens(0),
			OutputNonReasoning: tokens(100_000),
		},
	})
	// 10 + 2×1 + 12.5 + 0.1×50 = 29.5 USD
	assertExactCost(t, result, costExpectation{microUSD: 29_500_000, nanoUSD: 29_500_000_000})
}

// 旧格式只报缓存写总量:应当走既有的 TTL 区间路径(5m..1h 上下界),
// 而不是 canonical_usage_unknown 拒算。
func TestClaudeLegacyCacheWriteTotalFallsBackToRange(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-fable-5",
		At: catalogDate, Usage: pricing.TokenBreakdown{
			InputNonCached: tokens(0), CacheRead: tokens(0),
			CacheWrite:         tokens(1_000_000),
			OutputNonReasoning: tokens(0),
		},
	})
	if result.Rule == "canonical_usage_unknown" {
		t.Fatalf("legacy cache-write total must not be rejected: %#v", result)
	}
	if result.CostRange == nil || result.CostRange.MinMicroUSD != 12_500_000 || result.CostRange.MaxMicroUSD != 20_000_000 {
		t.Fatalf("legacy cache-write range = %#v", result.CostRange)
	}
}

// 真机形态(2026-08-17):codex 的 token_count 只报 input/cached_input/output/reasoning,
// 结构上没有「缓存写」这个概念;而 gpt-5.6-sol 等目录条目带 cacheWrite 费率,
// 于是 nil 被当成「未知量」拒算——19,591 条 openai attempt(2.49B token)永远无费用。
// 契约:缓存写分量缺失即 0(真发生过就会被上报),不阻断可精确计算的费用。
func TestOpenAIShapeWithoutCacheWritePricesExactly(t *testing.T) {
	catalog := loadCatalog(t)
	requestTokens := int64(1_000)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol",
		At: catalogDate, Usage: pricing.TokenBreakdown{
			InputNonCached: tokens(1_000_000), CacheRead: tokens(2_000_000),
			OutputNonReasoning: tokens(100_000), OutputReasoning: tokens(0),
		},
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	// 5 + 2×0.5 + 0.1×30 = 9 USD
	assertExactCost(t, result, costExpectation{microUSD: 9_000_000, nanoUSD: 9_000_000_000})
}

// 真的报了缓存写就照算,不能被「缺失即 0」的规范化抹掉。
func TestReportedCacheWriteStillPriced(t *testing.T) {
	catalog := loadCatalog(t)
	requestTokens := int64(1_000)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol",
		At: catalogDate, Usage: pricing.TokenBreakdown{
			InputNonCached: tokens(0), CacheRead: tokens(0), CacheWrite: tokens(1_000_000),
			OutputNonReasoning: tokens(0), OutputReasoning: tokens(0),
		},
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	assertExactCost(t, result, costExpectation{microUSD: 6_250_000, nanoUSD: 6_250_000_000})
}
