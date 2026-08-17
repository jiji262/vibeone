package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

var catalogDate = time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)

func TestUnknownAndUnpricedModelsHaveNoCostCoverage(t *testing.T) {
	catalog := loadCatalog(t)
	for _, model := range []string{"gpt-5.3-codex-spark", "gpt-5.3-codex-spark-preview"} {
		result := pricing.Estimate(catalog, pricing.Attempt{
			Provider: "openai", BillingSurface: "api", Model: model,
			At: catalogDate, Usage: known(100, 0, 0, 0, 0, 0, 0),
		})
		if result.CostMicroUSD != nil || result.Coverage {
			t.Fatalf("%s result = %#v, want unknown cost", model, result)
		}
	}
	zeroUsage := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.3-codex-spark", At: catalogDate,
	})
	if zeroUsage.CostMicroUSD != nil || zeroUsage.Coverage {
		t.Fatalf("unpriced model with zero reported tokens = %#v", zeroUsage)
	}
}

func TestUnknownAnthropicCacheWriteTTLReturnsRangeNotFalsePrecision(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-4-6",
		At: catalogDate, Usage: known(0, 0, 0, 0, 0, 0, 0),
		UnclassifiedCacheWriteTokens: tokens(1_000_000),
	})
	if result.CostMicroUSD != nil || result.Coverage || result.CostRange == nil {
		t.Fatalf("unknown TTL result = %#v", result)
	}
	if result.CostRange.MinMicroUSD != 3_750_000 || result.CostRange.MaxMicroUSD != 6_000_000 {
		t.Fatalf("unknown TTL range = %#v", result.CostRange)
	}
	if result.Confidence != pricing.ConfidenceLower {
		t.Fatalf("confidence = %q, want lower", result.Confidence)
	}
}

func TestGPT56RequestThresholdPricesWholeRequest(t *testing.T) {
	catalog := loadCatalog(t)
	requestTokens := int64(272_001)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate,
		Usage:   known(1_000, 0, 0, 0, 0, 1_000, 0),
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	assertExactCost(t, result, costExpectation{microUSD: 55_000, nanoUSD: 55_000_000})
	if result.Rule != "request_input_gt_272000" {
		t.Fatalf("rule = %q", result.Rule)
	}
}

// 原契约是「维度未知就拒算」,那是把规则读反了:规则说的是*超过*阈值才乘倍率,
// 未知不等于超过。真机 67,476 条(gpt-5.4 全量 + gpt-5.5 大半)因此永远没有费用,
// 而 session 作用域的维度采集器根本算不出来,拒算不是「等数据」而是永久为空。
// 新契约:按基础档出价,但置信度降级、Rule 点名这条假设。
func TestMissingLongContextDimensionFallsBackToBaseTier(t *testing.T) {
	catalog := loadCatalog(t)
	for _, model := range []string{"gpt-5.6-sol", "gpt-5.5", "gpt-5.4"} {
		result := pricing.Estimate(catalog, pricing.Attempt{
			Provider: "openai", BillingSurface: "api", Model: model,
			At: catalogDate, Usage: known(1_000, 0, 0, 0, 0, 0, 0),
		})
		if !result.Coverage || result.CostMicroUSD == nil {
			t.Fatalf("%s missing context result = %#v", model, result)
		}
		if result.Rule != "long_context_dimension_assumed_base" || result.Confidence != pricing.ConfidenceApproximate {
			t.Fatalf("%s assumption not disclosed: %#v", model, result)
		}
	}
}

func TestNegativeLongContextDimensionsAreRejected(t *testing.T) {
	catalog := loadCatalog(t)
	negative := int64(-1)
	tests := []struct {
		name, model string
		dimensions  pricing.LongContextDimensions
	}{
		{"request scope", "gpt-5.6-sol", pricing.LongContextDimensions{RequestInputTokens: &negative}},
		{"session scope", "gpt-5.5", pricing.LongContextDimensions{SessionInputTokens: &negative}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := pricing.Estimate(catalog, pricing.Attempt{
				Provider: "openai", BillingSurface: "api", Model: test.model,
				At: catalogDate, Usage: known(1_000, 0, 0, 0, 0, 0, 0), Context: test.dimensions,
			})
			if result.Coverage || result.CostMicroUSD != nil || result.Rule != "invalid_long_context_dimension" {
				t.Fatalf("negative dimension result = %#v", result)
			}
		})
	}
}

func TestInclusiveReasoningTotalsAreSplitBeforePricing(t *testing.T) {
	usage, err := pricing.NormalizeInclusiveUsage(pricing.InclusiveTokenTotals{
		InputTotal: 200, CacheRead: 50, OutputTotal: 100, OutputReasoning: 40,
	})
	if err != nil {
		t.Fatalf("normalize inclusive usage: %v", err)
	}
	if *usage.InputNonCached != 150 || *usage.CacheRead != 50 {
		t.Fatalf("normalized input = %#v", usage)
	}
	if *usage.OutputNonReasoning != 60 || *usage.OutputReasoning != 40 {
		t.Fatalf("normalized output = %#v", usage)
	}
	catalog := loadCatalog(t)
	requestTokens := int64(200)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol",
		At: catalogDate, Usage: usage,
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	assertExactCost(t, result, costExpectation{microUSD: 3_775, nanoUSD: 3_775_000})
}

func TestCostUsesFixedPointNanoUSDWithoutFloatAccumulation(t *testing.T) {
	catalog := loadCatalog(t)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.1-codex-mini",
		At:    catalogDate,
		Usage: known(1, 1, 0, 0, 0, 0, 2),
	})
	assertExactCost(t, result, costExpectation{microUSD: 4, nanoUSD: 4_275})
}

// 用「同一模型两个生效窗口」的合成目录验证:按日期重估不改写历史结果,
// 且不同计费窗口产出条目级的 snapshot ID。(内嵌目录里 sonnet-5 涨价已取消,
// 不再有真实的分段价可依赖。)
func TestEstimatingNewDateDoesNotMutateHistoricalResult(t *testing.T) {
	embedded := loadCatalog(t)
	base, ok := embedded.Lookup(pricing.LookupInput{Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: catalogDate})
	if !ok {
		t.Fatal("sonnet-5 entry missing from embedded catalog")
	}
	cutover := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	early, late := base, base
	early.EffectiveTo = &cutover
	lateInput, lateOutput := "3", "15"
	late.EffectiveFrom = cutover
	late.Rates.Input, late.Rates.Output = &lateInput, &lateOutput
	catalog := pricing.Catalog{Version: "2026-08-16", Entries: []pricing.Entry{early, late}}

	oldAttempt := pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5",
		At: catalogDate, Usage: known(1_000_000, 0, 0, 0, 0, 0, 0),
		UnclassifiedCacheWriteTokens: tokens(0),
	}
	historical := pricing.Estimate(catalog, oldAttempt)
	oldCost := *historical.CostMicroUSD

	newAttempt := oldAttempt
	newAttempt.At = cutover
	current := pricing.Estimate(catalog, newAttempt)
	if *historical.CostMicroUSD != oldCost || oldCost != 2_000_000 {
		t.Fatalf("historical result mutated: %#v", historical)
	}
	if *current.CostMicroUSD != 3_000_000 || current.CatalogVersion != "2026-08-16" {
		t.Fatalf("current result = %#v", current)
	}
	if historical.Family == "" || historical.Rule == "" || historical.SourceURL == "" {
		t.Fatalf("historical pricing provenance missing: %#v", historical)
	}
	if historical.PricingSnapshotID == "" || historical.PricingSnapshotID == current.PricingSnapshotID {
		t.Fatalf("pricing snapshot identities are not entry-specific: old=%#v new=%#v", historical, current)
	}
}

func TestSnapshotIdentityChangesWithBillingContent(t *testing.T) {
	catalog := loadCatalog(t)
	entry, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.1-codex-mini", At: catalogDate})
	attempt := pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: entry.CanonicalModel,
		At: catalogDate, Usage: known(1, 0, 0, 0, 0, 0, 0),
	}
	first := pricing.Estimate(pricing.Catalog{Version: "same", Entries: []pricing.Entry{entry}}, attempt)
	changed := entry
	newRate := "0.251"
	changed.Rates.Input = &newRate
	second := pricing.Estimate(pricing.Catalog{Version: "same", Entries: []pricing.Entry{changed}}, attempt)
	if first.PricingSnapshotID == second.PricingSnapshotID {
		t.Fatalf("billing change kept snapshot ID %q", first.PricingSnapshotID)
	}
}

func TestSnapshotIdentityCanonicalizesEffectiveTimesToUTC(t *testing.T) {
	catalog := loadCatalog(t)
	entry, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.1-codex-mini", At: catalogDate})
	first := pricing.Catalog{Version: "same", Entries: []pricing.Entry{entry}}
	shifted := entry
	shifted.EffectiveFrom = entry.EffectiveFrom.In(time.FixedZone("UTC+8", 8*60*60))
	second := pricing.Catalog{Version: "same", Entries: []pricing.Entry{shifted}}
	attempt := pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: entry.CanonicalModel,
		At: catalogDate, Usage: known(1, 0, 0, 0, 0, 0, 0),
	}
	if pricing.Estimate(first, attempt).PricingSnapshotID != pricing.Estimate(second, attempt).PricingSnapshotID {
		t.Fatal("same effective instant produced different snapshot IDs")
	}
}

func TestGenericOpenAICacheWriteUsesGenericRate(t *testing.T) {
	catalog := loadCatalog(t)
	requestTokens := int64(1_000)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate,
		Usage:   known(0, 0, 1_000, 0, 0, 0, 0),
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	assertExactCost(t, result, costExpectation{microUSD: 6_250, nanoUSD: 6_250_000})
}

func TestUnknownRequiredComponentsDoNotGetExactCoverage(t *testing.T) {
	catalog := loadCatalog(t)
	requestTokens := int64(1_000)
	usage := known(1_000, 0, 0, 0, 0, 0, 0)
	usage.CacheWrite = nil
	openAI := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate,
		Usage: usage, Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	if openAI.Coverage || openAI.CostMicroUSD != nil {
		t.Fatalf("unknown generic cache write priced exactly: %#v", openAI)
	}
	// 缓存写分桶已知(哪怕为 0)时,未分类字段缺失按 0 规范化,可精确定价——
	// claude-code 数据源只在有剩余量时才写该字段,缺失即"没有剩余"。
	anthropic := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8",
		At: catalogDate, Usage: known(1_000, 0, 0, 0, 0, 0, 0),
	})
	if !anthropic.Coverage || anthropic.CostMicroUSD == nil {
		t.Fatalf("known TTL buckets with absent unclassified must price: %#v", anthropic)
	}
	// 真正的未知:缓存写所有字段全缺——不能臆断为零,仍拒算。
	allUnknown := known(1_000, 0, 0, 0, 0, 0, 0)
	allUnknown.CacheWrite, allUnknown.CacheWrite5m, allUnknown.CacheWrite1h = nil, nil, nil
	rejected := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8",
		At: catalogDate, Usage: allUnknown,
	})
	if rejected.Coverage || rejected.CostMicroUSD != nil {
		t.Fatalf("fully unknown Anthropic cache writes priced exactly: %#v", rejected)
	}
}

func TestUnknownCacheWriteRangeRejectsOverflow(t *testing.T) {
	catalog := loadCatalog(t)
	maximum := int64(^uint64(0) >> 1)
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8",
		At: catalogDate, Usage: known(0, 0, 0, 0, 0, 0, 0),
		UnclassifiedCacheWriteTokens: &maximum,
	})
	if result.Coverage || result.CostMicroUSD != nil || result.CostRange != nil {
		t.Fatalf("overflow produced a priced range: %#v", result)
	}
}

func TestPlannedLongContextRuleDoesNotApplyMultiplier(t *testing.T) {
	catalog := loadCatalog(t)
	entry, _ := catalog.Lookup(pricing.LookupInput{Provider: "openai", BillingSurface: "api", Model: "gpt-5.6-sol", At: catalogDate})
	entry.LongContext.Status = "planned"
	synthetic := pricing.Catalog{Version: "synthetic", Entries: []pricing.Entry{entry}}
	requestTokens := int64(272_001)
	result := pricing.Estimate(synthetic, pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: entry.CanonicalModel, At: catalogDate,
		Usage:   known(1_000, 0, 0, 0, 0, 0, 0),
		Context: pricing.LongContextDimensions{RequestInputTokens: &requestTokens},
	})
	if result.Coverage || result.CostMicroUSD != nil || result.Rule != "long_context_rule_inactive" {
		t.Fatalf("planned long-context result = %#v", result)
	}
}

func TestRegionAndTierMustMatchExactPricingRoute(t *testing.T) {
	input, output := "1", "2"
	entry := pricing.Entry{
		Provider: "openai", BillingSurface: "api", CanonicalModel: "route-model",
		Region: "us-east-1", Tier: "priority", Family: "route-family", EffectiveFrom: catalogDate,
		Currency: "USD", Unit: "USD/MTok", Rates: pricing.Rates{Input: &input, Output: &output},
		SourceURL: "https://developers.openai.com/api/docs/models/route-model",
	}
	catalog := pricing.Catalog{Version: "route-v1", Entries: []pricing.Entry{entry}}
	attempt := pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "route-model", At: catalogDate,
		Region: "us-east-1", Tier: "priority", Usage: known(1_000, 0, 0, 0, 0, 0, 0),
	}
	result := pricing.Estimate(catalog, attempt)
	assertExactCost(t, result, costExpectation{microUSD: 1_000, nanoUSD: 1_000_000})
	if result.PricingSnapshotID == "" {
		t.Fatal("exact route result must freeze a pricing snapshot ID")
	}
	attempt.Tier = "standard"
	if mismatched := pricing.Estimate(catalog, attempt); mismatched.Coverage {
		t.Fatalf("mismatched route was priced: %#v", mismatched)
	}
}
