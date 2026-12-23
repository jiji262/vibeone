package store

import (
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 四种缓存写入各自单独出现在一次调用里,漏加哪一种,合计都对不上。
func TestAnnualSummaryCountsEveryCacheWriteKind(t *testing.T) {
	db := openTestStore(t)
	at := shanghai(t, "2026-08-09 10:00")
	calls := []annualCall{
		{id: "untimed", tokens: usage.TokenUsage{InputCacheWrite: usage.Int64(1)}},
		{id: "5m", tokens: usage.TokenUsage{InputCacheWrite5m: usage.Int64(20)}},
		{id: "1h", tokens: usage.TokenUsage{InputCacheWrite1h: usage.Int64(300)}},
		{id: "unknown", tokens: usage.TokenUsage{InputCacheWriteUnknown: usage.Int64(4000)}},
	}
	for index := range calls {
		calls[index].tool, calls[index].model, calls[index].at = usage.SourceClaude, "claude-opus-5", at
	}
	seedAnnualCalls(t, db, calls...)

	summary := annualSummary(t, db, 2026)
	want := usage.AnnualTokens{CacheWrite: 4321}
	if summary.Days[0].Tokens != want || summary.Models[0].Tokens != want || summary.Tools[0].Tokens != want {
		t.Fatalf("day = %+v, model = %+v, tool = %+v, want %+v",
			summary.Days[0].Tokens, summary.Models[0].Tokens, summary.Tools[0].Tokens, want)
	}
}

// 按社区价估算的部分单独报出来,它已经包含在已知费用里,不是另一笔。
func TestAnnualSummaryReportsCommunityPricedPart(t *testing.T) {
	db := openTestStore(t)
	at := shanghai(t, "2026-08-09 10:00")
	seedAnnualCalls(t, db,
		annualCall{id: "official", tool: usage.SourceCodex, model: "gpt-5", at: at, tokens: annualTokens(10, 0, 0),
			cost: usage.Int64(25), costSource: string(pricing.CostSourceCatalog)},
		annualCall{id: "community", tool: usage.SourceCodex, model: "kimi-k3", at: at, tokens: annualTokens(10, 0, 0),
			cost: usage.Int64(7), costSource: string(pricing.CostSourceCommunity)},
	)

	summary := annualSummary(t, db, 2026)
	want := usage.AnnualCost{KnownMicroUSD: 32, ApproximateMicroUSD: 7, PricedCalls: 2, TotalCalls: 2}
	if summary.Days[0].Cost != want || summary.Tools[0].Cost != want {
		t.Fatalf("day = %+v, tool = %+v, want %+v", summary.Days[0].Cost, summary.Tools[0].Cost, want)
	}
}
