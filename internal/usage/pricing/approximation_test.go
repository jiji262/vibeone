package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

type estimateCase struct {
	name      string
	provider  string
	model     string
	at        time.Time
	usage     pricing.TokenBreakdown
	context   pricing.LongContextDimensions
	wantRule  string
	wantConf  pricing.Confidence
	wantMicro *int64 // nil 表示不应算出金额
}

// 真机事故(2026-08-17):90 天窗口我们算 $23,857,独立第三方按同一批 token 算
// $49,725——差额全在定价覆盖率。model_unpriced 的 98,668 条里 88,659 条的模型
// 就在目录里,只是调用早于该条目的 effectiveFrom(目录是后来才建的)。
// 契约:早于目录起始日按该模型最早已知价外推,并如实标注这是外推。
func TestEstimateApproximationContract(t *testing.T) {
	catalog := loadCatalog(t)
	inputOnly := known(1_000_000, 0, 0, 0, 0, 0, 0)
	overThreshold := int64(272_001)
	for _, test := range approximationCases(inputOnly, overThreshold) {
		t.Run(test.name, func(t *testing.T) {
			result := pricing.Estimate(catalog, pricing.Attempt{
				Provider: test.provider, BillingSurface: "api", Model: test.model,
				At: test.at, Usage: test.usage, Context: test.context,
			})
			assertEstimate(t, result, test)
		})
	}
}

func approximationCases(inputOnly pricing.TokenBreakdown, overThreshold int64) []estimateCase {
	beforeCatalog := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	return []estimateCase{
		{
			name: "生效期内仍是精确价", provider: "anthropic", model: "claude-opus-4-8", at: catalogDate,
			usage: inputOnly, wantRule: "base", wantConf: pricing.ConfidenceExact, wantMicro: tokens(5_000_000),
		},
		{
			// claude-opus-4-8 目录 from=2026-06-17,06-05..06-16 的 6,969 条曾全部未定价。
			name: "早于目录起始日按最早价外推", provider: "anthropic", model: "claude-opus-4-8", at: beforeCatalog,
			usage: inputOnly, wantRule: "extrapolated_earliest+base",
			wantConf: pricing.ConfidenceApproximate, wantMicro: tokens(5_000_000),
		},
		{
			name: "模型不在目录里仍然拒算", provider: "openai", model: "gpt-5.3-codex-spark", at: catalogDate,
			usage: inputOnly, wantRule: "model_unpriced", wantConf: pricing.ConfidenceUnknown,
		},
		{
			name: "长上下文维度缺失走基础档", provider: "openai", model: "gpt-5.5", at: catalogDate,
			usage: inputOnly, wantRule: "long_context_dimension_assumed_base",
			wantConf: pricing.ConfidenceApproximate, wantMicro: tokens(5_000_000),
		},
		{
			name: "维度存在且超阈值仍走倍率", provider: "openai", model: "gpt-5.6-sol", at: catalogDate,
			usage: inputOnly, context: pricing.LongContextDimensions{RequestInputTokens: &overThreshold},
			wantRule: "request_input_gt_272000", wantConf: pricing.ConfidenceExact, wantMicro: tokens(10_000_000),
		},
		{
			// gpt-5.5 目录 from=2026-06-01 且规则是 session 作用域:两处兜底叠加。
			name: "外推与基础档假设可以叠加", provider: "openai", model: "gpt-5.5",
			at: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), usage: inputOnly,
			wantRule: "extrapolated_earliest+long_context_dimension_assumed_base",
			wantConf: pricing.ConfidenceApproximate, wantMicro: tokens(5_000_000),
		},
	}
}

func assertEstimate(t *testing.T, result pricing.Result, want estimateCase) {
	t.Helper()
	if result.Rule != want.wantRule || result.Confidence != want.wantConf {
		t.Fatalf("rule/confidence = %q/%q, want %q/%q", result.Rule, result.Confidence, want.wantRule, want.wantConf)
	}
	if want.wantMicro == nil {
		if result.Coverage || result.CostMicroUSD != nil {
			t.Fatalf("unpriced case produced a cost: %#v", result)
		}
		return
	}
	if !result.Coverage || result.CostMicroUSD == nil || *result.CostMicroUSD != *want.wantMicro {
		t.Fatalf("cost = %#v, want %d micro", result, *want.wantMicro)
	}
}

// 价格下线(at 晚于唯一条目的 effectiveTo)是真实的目录缺口,不能拿最早条目来顶——
// 外推只补「目录建得比调用晚」这一种情况。
func TestWithdrawnPriceIsNotExtrapolatedForward(t *testing.T) {
	bounded := entryWithEffectiveTo(t)
	catalog := pricing.Catalog{Version: "2026-08-16", Entries: []pricing.Entry{bounded}}
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: bounded.Provider, BillingSurface: bounded.BillingSurface, Model: bounded.CanonicalModel,
		At: bounded.EffectiveTo.AddDate(0, 1, 0), Usage: known(1_000_000, 0, 0, 0, 0, 0, 0),
	})
	if result.Coverage || result.Rule != "model_unpriced" {
		t.Fatalf("withdrawn price was extrapolated forward: %#v", result)
	}
}

// 同一模型有多个计费窗口时,外推必须取 effectiveFrom 最早的那条,而不是碰到的第一条。
func TestExtrapolationPicksEarliestKnownPrice(t *testing.T) {
	early, late := splitSonnetPriceWindows(t)
	// 故意把晚窗口排在前面,证明结果不依赖条目顺序。
	catalog := pricing.Catalog{Version: "2026-08-16", Entries: []pricing.Entry{late, early}}
	result := pricing.Estimate(catalog, pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5",
		At: early.EffectiveFrom.AddDate(0, -1, 0), Usage: known(1_000_000, 0, 0, 0, 0, 0, 0),
	})
	if result.Rule != "extrapolated_earliest+base" || result.CostMicroUSD == nil || *result.CostMicroUSD != 2_000_000 {
		t.Fatalf("extrapolated result = %#v, want earliest window price", result)
	}
}

// ResolveModel 与 Estimate 必须落在同一条目上:摄入侧用前者建快照、后者写
// pricing_snapshot_id,两边不一致会写出指向空快照的外键。
func TestResolveModelAndEstimateAgreeOnExtrapolatedEntry(t *testing.T) {
	catalog := loadCatalog(t)
	early := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	entry, found := pricing.ResolveModel(catalog, pricing.ResolveInput{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-opus-4-8", At: early,
	})
	if !found || entry.CanonicalModel != "claude-opus-4-8" {
		t.Fatalf("resolve before catalog start = %#v, %v", entry, found)
	}
	attempt := pricing.Attempt{
		Provider: "anthropic", BillingSurface: "api", Model: entry.CanonicalModel,
		At: early, Usage: known(1_000_000, 0, 0, 0, 0, 0, 0),
	}
	extrapolated := pricing.Estimate(catalog, attempt)
	attempt.At = catalogDate
	exact := pricing.Estimate(catalog, attempt)
	if extrapolated.PricingSnapshotID == "" || extrapolated.PricingSnapshotID != exact.PricingSnapshotID {
		t.Fatalf("extrapolated snapshot %q != in-window snapshot %q",
			extrapolated.PricingSnapshotID, exact.PricingSnapshotID)
	}
}

// splitSonnetPriceWindows 把内嵌 sonnet-5 条目切成前后两个计费窗口(内嵌目录已无分段价)。
func splitSonnetPriceWindows(t *testing.T) (pricing.Entry, pricing.Entry) {
	t.Helper()
	catalog := loadCatalog(t)
	base, ok := catalog.Lookup(pricing.LookupInput{
		Provider: "anthropic", BillingSurface: "api", Model: "claude-sonnet-5", At: catalogDate,
	})
	if !ok {
		t.Fatal("sonnet-5 entry missing from embedded catalog")
	}
	cutover := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	early, late := base, base
	early.EffectiveTo = &cutover
	lateInput, lateOutput := "3", "15"
	late.EffectiveFrom = cutover
	late.Rates.Input, late.Rates.Output = &lateInput, &lateOutput
	return early, late
}
