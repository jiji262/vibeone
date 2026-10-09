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

func TestSnapshotEntryStillAppliesOnlyWhenRatesAndIntervalSurvive(t *testing.T) {
	stale := appliesFixture(appliesLaunch, nil, "5", "30")
	rewritten := appliesFixture(appliesLaunch, nil, "5.000", "30.0")
	defaultRoute := appliesFixture(appliesLaunch, nil, "5", "30")
	defaultRoute.Region, defaultRoute.Tier = "", ""
	longContext := appliesFixture(appliesLaunch, nil, "5", "30")
	longContext.LongContext.OutputMultiplier = "2"
	otherProvider := appliesFixture(appliesLaunch, nil, "5", "30")
	otherProvider.Provider = "anthropic"
	cases := []struct {
		name     string
		entries  []pricing.Entry
		snapshot pricing.Entry
		want     bool
	}{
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
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			catalog := pricing.Catalog{Version: "2026-10-09", Entries: test.entries}
			if got := pricing.SnapshotEntryStillApplies(catalog, test.snapshot); got != test.want {
				t.Fatalf("SnapshotEntryStillApplies = %v, want %v", got, test.want)
			}
		})
	}
}
