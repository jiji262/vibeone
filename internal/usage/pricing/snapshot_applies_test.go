package pricing_test

import (
	"testing"
	"time"

	"cursor/internal/usage/pricing"
)

var (
	appliesLaunch = time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	appliesPromo  = time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
)

type appliesCase struct {
	name     string
	entries  []pricing.Entry
	snapshot pricing.Entry
	want     bool
}

func appliesFixture(from time.Time, to *time.Time, input, output string) pricing.Entry {
	read, write := "0.5", "6.25"
	return pricing.Entry{
		Provider: "openai", BillingSurface: "api", Region: "global", Tier: "default",
		CanonicalModel: "gpt-5.6-sol", Family: "gpt-5.6", EffectiveFrom: from, EffectiveTo: to,
		Currency: "USD", Unit: "USD/MTok", ToolUnit: "USD/call",
		Rates: pricing.Rates{Input: &input, CacheRead: &read, CacheWrite: &write, Output: &output},
		LongContext: &pricing.LongContextRule{Scope: "request", ThresholdTokens: 272_000,
			InputMultiplier: "2", OutputMultiplier: "1.5", Status: "active"},
		SourceURL: "https://developers.openai.com/api/docs/models/gpt-5.6-sol",
	}
}

func appliesUntil(value time.Time) *time.Time {
	return &value
}

func appliesRate(value string) *string {
	return &value
}

// appliesVariant 在基准条目(gpt-5.6-sol,08-05 起开放,$5/$30)上只改一处,
// 让每条反例只违反一个判据:去掉哪个判据,就由对应那条用例变红。
func appliesVariant(change func(entry *pricing.Entry)) pricing.Entry {
	entry := appliesFixture(appliesLaunch, nil, "5", "30")
	change(&entry)
	return entry
}

func runAppliesCases(t *testing.T, cases []appliesCase) {
	t.Helper()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := pricing.Catalog{Version: "2026-10-09", Entries: test.entries}
			if got := pricing.SnapshotEntryStillApplies(catalog, test.snapshot); got != test.want {
				t.Fatalf("SnapshotEntryStillApplies = %v, want %v", got, test.want)
			}
		})
	}
}

func TestSnapshotEntryStillAppliesOnlyWhenRatesAndIntervalSurvive(t *testing.T) {
	stale := appliesFixture(appliesLaunch, nil, "5", "30")
	rewritten := appliesFixture(appliesLaunch, nil, "5.000", "30.0")
	defaultRoute := appliesVariant(func(entry *pricing.Entry) { entry.Region, entry.Tier = "", "" })
	longContext := appliesVariant(func(entry *pricing.Entry) { entry.LongContext.OutputMultiplier = "2" })
	otherProvider := appliesVariant(func(entry *pricing.Entry) { entry.Provider = "anthropic" })
	runAppliesCases(t, []appliesCase{
		{"同一条目", []pricing.Entry{stale}, stale, true},
		{"费率写法不同但数值相同", []pricing.Entry{rewritten}, stale, true},
		{"缺省区域层级与 global/default 等价", []pricing.Entry{defaultRoute}, stale, true},
		{"新版起点更早仍覆盖", []pricing.Entry{appliesFixture(appliesLaunch.AddDate(0, -1, 0), nil, "5", "30")}, stale, true},
		{"有终点的快照被开放条目覆盖", []pricing.Entry{stale}, appliesFixture(appliesLaunch, appliesUntil(appliesPromo), "5", "30"), true},
		{"同一时段费率被修正", []pricing.Entry{appliesFixture(appliesLaunch, nil, "4", "20")}, stale, false},
		{"区间被拆成原价与促销两段", []pricing.Entry{
			appliesFixture(appliesLaunch, appliesUntil(appliesPromo), "5", "30"),
			appliesFixture(appliesPromo, nil, "4", "20"),
		}, stale, false},
		{"长上下文倍率被修正", []pricing.Entry{longContext}, stale, false},
		{"模型从表里删掉", nil, stale, false},
		{"provider 不同", []pricing.Entry{otherProvider}, stale, false},
	})
}

// 计费路由、生效区间与费率:每条反例都只差一处,其余与快照逐字段相同。
func TestSnapshotEntryStillAppliesRequiresSameRouteIntervalAndRates(t *testing.T) {
	stale := appliesFixture(appliesLaunch, nil, "5", "30")
	withCacheWrite1h := appliesVariant(func(entry *pricing.Entry) { entry.Rates.CacheWrite1h = appliesRate("10") })
	closedAtPromo := appliesFixture(appliesLaunch, appliesUntil(appliesPromo), "5", "30")
	runAppliesCases(t, []appliesCase{
		{"规范模型名不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.CanonicalModel = "gpt-5.6-terra" })}, stale, false},
		{"计费面不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.BillingSurface = "batch" })}, stale, false},
		{"区域不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.Region = "us" })}, stale, false},
		{"层级不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.Tier = "priority" })}, stale, false},
		{"新版起点后移且费率不变", []pricing.Entry{appliesFixture(appliesLaunch.AddDate(0, 0, 5), nil, "5", "30")}, stale, false},
		{"新版终点早于快照终点", []pricing.Entry{appliesFixture(appliesLaunch, appliesUntil(appliesPromo.AddDate(0, 0, -1)), "5", "30")}, closedAtPromo, false},
		{"新版终点与快照终点相同", []pricing.Entry{closedAtPromo}, closedAtPromo, true},
		{"新表补上快照没有的费率", []pricing.Entry{withCacheWrite1h}, stale, false},
		{"快照有的费率新表里为空", []pricing.Entry{stale}, withCacheWrite1h, false},
		{"工具费被修正", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.Rates.Tool = appliesRate("0.02") })},
			appliesVariant(func(entry *pricing.Entry) { entry.Rates.Tool = appliesRate("0.01") }), false},
	})
}

// 长上下文规则:有无、作用域、阈值、状态与两个倍率都要一致,倍率按数值比较。
func TestSnapshotEntryStillAppliesRequiresSameLongContextRule(t *testing.T) {
	stale := appliesFixture(appliesLaunch, nil, "5", "30")
	withoutRule := appliesVariant(func(entry *pricing.Entry) { entry.LongContext = nil })
	runAppliesCases(t, []appliesCase{
		{"两边都没有长上下文规则", []pricing.Entry{withoutRule}, withoutRule, true},
		{"倍率写法不同但数值相同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) {
			entry.LongContext.InputMultiplier, entry.LongContext.OutputMultiplier = "2.0", "1.50"
		})}, stale, true},
		{"新表补上长上下文规则", []pricing.Entry{stale}, withoutRule, false},
		{"新表删掉长上下文规则", []pricing.Entry{withoutRule}, stale, false},
		{"作用域不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.LongContext.Scope = "session" })}, stale, false},
		{"阈值不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.LongContext.ThresholdTokens = 200_000 })}, stale, false},
		{"状态不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.LongContext.Status = "published" })}, stale, false},
		{"输入倍率不同", []pricing.Entry{appliesVariant(func(entry *pricing.Entry) { entry.LongContext.InputMultiplier = "3" })}, stale, false},
	})
}
