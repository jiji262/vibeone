package pricing_test

import (
	"math"
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

// lateCatalogDate 是 2026-10-09 版精选表核对官方页的日期,新条目此时都已生效。
var lateCatalogDate = time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)

// rateRatioTolerance 只容浮点误差;费率写错一位小数会差出数量级。
const rateRatioTolerance = 1e-9

type lateModelRates struct {
	provider, model                              string
	input, read, write, write5m, write1h, output string
}

// 2026-10-09 补入与修正的条目逐项钉住官方价:Anthropic 取 platform.claude.com 的 pricing 页,
// OpenAI 取 developers.openai.com 的模型页(均为 2026-10-09 核对)。
// gpt-5.3-codex-spark、codex-auto-review 没有公开 API 价,刻意不收。
func TestEmbeddedCatalogPinsLateModelOfficialRates(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []lateModelRates{
		{"anthropic", "claude-opus-5-5", "4", "0.2", "", "5", "8", "20"},
		{"anthropic", "claude-sonnet-5-5", "2", "0.1", "", "2.5", "4", "10"},
		{"anthropic", "claude-fable-5-1", "10", "0.25", "", "12.5", "20", "50"},
		{"anthropic", "claude-haiku-5-5", "0.1", "0.01", "", "0.125", "0.2", "0.5"},
		{"openai", "gpt-6-sol", "2", "0.2", "2.5", "", "", "10"},
		{"openai", "gpt-6.1-sol", "2", "0.1", "2.5", "", "", "10"},
		{"openai", "gpt-6-astra", "10", "1", "12.5", "", "", "50"},
		// 促销价,官方写明「至少持续到 2026-11-21」;到期后按官方新价另开一段。
		{"openai", "gpt-5.6-sol", "4", "0.4", "5", "", "", "20"},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		assertRequiredRates(t, want.model, entry,
			[]string{want.input, want.read, want.write, want.write5m, want.write1h, want.output})
		assertOfficialProvenance(t, want.provider, want.model, entry)
	}
	for _, model := range []string{"gpt-5.3-codex-spark", "codex-auto-review"} {
		if catalog.KnowsModel("openai", model) {
			t.Fatalf("%s 没有公开 API 价,不应进精选表", model)
		}
	}
}

// 上线日取官方公告日;没有公告时取官方定价页首次列出该模型的日期(Wayback Machine 快照)。
// 每个日期的出处 URL 记在引入它的提交说明里。早于上线日的调用走 extrapolated_earliest。
func TestEmbeddedCatalogPinsLateModelLaunchDates(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		from            time.Time
	}{
		{"anthropic", "claude-fable-5-1", lateDay(time.September, 1)},
		{"anthropic", "claude-opus-5-5", lateDay(time.September, 22)},
		{"anthropic", "claude-sonnet-5-5", lateDay(time.September, 28)},
		{"anthropic", "claude-haiku-5-5", lateDay(time.October, 7)},
		{"openai", "gpt-6-astra", lateDay(time.September, 3)},
		{"openai", "gpt-6-sol", lateDay(time.September, 22)},
		{"openai", "gpt-6.1-sol", lateDay(time.September, 29)},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		if !entry.EffectiveFrom.Equal(want.from) || entry.EffectiveTo != nil {
			t.Fatalf("%s effective = %s..%v, want %s..", want.model, entry.EffectiveFrom, entry.EffectiveTo, want.from)
		}
	}
}

func TestEmbeddedCatalogPinsLateModelLongContextRules(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		threshold       int64
		input, output   string
	}{
		// Haiku 5.5 按单次请求的提示长度分档,>100k 全部 ×5;4.6 之后的其余 Anthropic 模型全窗口同价。
		{"anthropic", "claude-haiku-5-5", 100_000, "5", "5"},
		{"openai", "gpt-6-sol", 272_000, "2", "1.5"},
		{"openai", "gpt-6.1-sol", 272_000, "2", "1.5"},
		{"openai", "gpt-6-astra", 272_000, "2", "1.5"},
		{"openai", "gpt-5.6-sol", 272_000, "2", "1.5"},
	} {
		rule := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate).LongContext
		if rule == nil || rule.Scope != "request" || rule.ThresholdTokens != want.threshold ||
			rule.InputMultiplier != want.input || rule.OutputMultiplier != want.output || rule.Status != "active" {
			t.Fatalf("%s long context = %#v", want.model, rule)
		}
	}
	for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-fable-5-1"} {
		if rule := lateLookup(t, catalog, "anthropic", model, lateCatalogDate).LongContext; rule != nil {
			t.Fatalf("%s must price the full window flat, got %#v", model, rule)
		}
	}
}

// 缓存倍率逐模型钉住官方脚注:Opus/Sonnet 5.5 缓存读 0.05×,Fable 5.1 0.025×,GPT-6.1 Sol 0.05×,其余 0.1×;
// Anthropic 5m/1h 写入为 1.25×/2×,OpenAI 缓存写为 1.25×。
func TestLateModelCacheMultipliersMatchOfficialFootnotes(t *testing.T) {
	catalog := loadCatalog(t)
	for _, want := range []struct {
		provider, model string
		read            float64
	}{
		{"anthropic", "claude-opus-5-5", 0.05}, {"anthropic", "claude-sonnet-5-5", 0.05},
		{"anthropic", "claude-fable-5-1", 0.025}, {"anthropic", "claude-haiku-5-5", 0.1},
		{"openai", "gpt-6-sol", 0.1}, {"openai", "gpt-6.1-sol", 0.05},
		{"openai", "gpt-6-astra", 0.1}, {"openai", "gpt-5.6-sol", 0.1},
	} {
		entry := lateLookup(t, catalog, want.provider, want.model, lateCatalogDate)
		input := mustRate(t, want.model, entry.Rates.Input)
		assertRateRatio(t, want.model+" cacheRead", mustRate(t, want.model, entry.Rates.CacheRead)/input, want.read)
		if want.provider == "openai" {
			assertRateRatio(t, want.model+" cacheWrite", mustRate(t, want.model, entry.Rates.CacheWrite)/input, 1.25)
			continue
		}
		assertRateRatio(t, want.model+" cacheWrite5m", mustRate(t, want.model, entry.Rates.CacheWrite5m)/input, 1.25)
		assertRateRatio(t, want.model+" cacheWrite1h", mustRate(t, want.model, entry.Rates.CacheWrite1h)/input, 2)
	}
}

// GPT-5.6 Sol 促销价自 2026-08-21 起(OpenAI API changelog 的 Aug 21 条目),此前是 $5/$30 原价。
// 拆成两段而不是改写原条目:08-05 到 08-21 之间的调用当时确实按原价计费。
func TestGPT56SolPromotionStartsOnAugust21(t *testing.T) {
	catalog := loadCatalog(t)
	promo := lateDay(time.August, 21)
	list := lateLookup(t, catalog, "openai", "gpt-5.6-sol", promo.Add(-time.Nanosecond))
	assertRequiredRates(t, "gpt-5.6-sol list", list, []string{"5", "0.5", "6.25", "", "", "30"})
	sale := lateLookup(t, catalog, "openai", "gpt-5.6-sol-2026-08-05", promo)
	assertRequiredRates(t, "gpt-5.6-sol promo", sale, []string{"4", "0.4", "5", "", "", "20"})
	if list.EffectiveTo == nil || !list.EffectiveTo.Equal(promo) || !sale.EffectiveFrom.Equal(promo) {
		t.Fatalf("promotion boundary = %v / %s", list.EffectiveTo, sale.EffectiveFrom)
	}
}

// Haiku 5.5 的 100k 档按整次请求计:恰好 100,000 仍是低档,多一个 token 就全部 ×5。
func TestHaiku55PricesWholeRequestAboveHundredThousandPromptTokens(t *testing.T) {
	catalog := loadCatalog(t)
	tokens := known(1_000, 1_000, 0, 1_000, 1_000, 1_000, 0)
	for _, test := range []struct {
		prompt int64
		rule   string
		cost   costExpectation
	}{
		// 1000×(0.1+0.01+0.125+0.2+0.5) = 935 µUSD;高档 ×5 = 4,675 µUSD。
		{100_000, "base", costExpectation{microUSD: 935, nanoUSD: 935_000}},
		{100_001, "request_input_gt_100000", costExpectation{microUSD: 4_675, nanoUSD: 4_675_000}},
	} {
		prompt := test.prompt
		result := pricing.Estimate(catalog, pricing.Attempt{
			Provider: "anthropic", BillingSurface: "api", Model: "claude-haiku-5-5", At: lateCatalogDate,
			Usage: tokens, Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
		})
		assertExactCost(t, result, test.cost)
		if result.Rule != test.rule {
			t.Fatalf("prompt %d rule = %q, want %q", test.prompt, result.Rule, test.rule)
		}
	}
}

// GPT-6 系 >272K 输入:输入与缓存 ×2、输出 ×1.5,作用于整次请求。
func TestGPT61SolLongContextDoublesInputAndCacheRates(t *testing.T) {
	prompt := int64(272_001)
	result := pricing.Estimate(loadCatalog(t), pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "gpt-6.1-sol", At: lateCatalogDate,
		Usage:   known(1_000, 1_000, 1_000, 0, 0, 1_000, 0),
		Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
	})
	// 1000×2×2 + 1000×0.1×2 + 1000×2.5×2 + 1000×10×1.5 = 24,200 µUSD
	assertExactCost(t, result, costExpectation{microUSD: 24_200, nanoUSD: 24_200_000})
	if result.Rule != "request_input_gt_272000" {
		t.Fatalf("rule = %q", result.Rule)
	}
}

// 带前缀的 chatgpt/gpt-5.6-sol 归一化后按促销价计。
func TestPrefixedSolPricesAtPromotion(t *testing.T) {
	prompt := int64(1_000)
	result := pricing.Estimate(loadCatalog(t), pricing.Attempt{
		Provider: "openai", BillingSurface: "api", Model: "chatgpt/gpt-5.6-sol", At: lateCatalogDate,
		Usage: known(1_000, 0, 0, 0, 0, 0, 0), Context: pricing.LongContextDimensions{RequestInputTokens: &prompt},
	})
	assertExactCost(t, result, costExpectation{microUSD: 4_000, nanoUSD: 4_000_000})
}

func lateLookup(t *testing.T, catalog pricing.Catalog, provider, model string, at time.Time) pricing.Entry {
	t.Helper()
	entry, ok := catalog.Lookup(pricing.LookupInput{Provider: provider, BillingSurface: "api", Model: model, At: at})
	if !ok {
		t.Fatalf("missing %s/%s at %s", provider, model, at.Format(time.DateOnly))
	}
	return entry
}

func lateDay(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC)
}

func assertRateRatio(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > rateRatioTolerance {
		t.Fatalf("%s ratio = %v, want %v", label, got, want)
	}
}
