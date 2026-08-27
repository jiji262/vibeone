package store

import (
	"testing"

	"cursor/internal/usage"
)

func TestDashboardKPIsProjectsEveryOverviewMetric(t *testing.T) {
	totals := usage.DashboardKPIs{
		Sessions: 7, Requests: 11, Attempts: 13, ActiveSeconds: 60, TotalSeconds: 120,
		TotalMessages: 90, UserMessages: 30, Errors: 2, Retries: 3, P95LatencyMillis: 450,
		TokenUsage: usage.TokenUsage{
			InputNonCached: usage.Int64(100), InputCacheRead: usage.Int64(200),
			InputCacheWrite: usage.Int64(50), OutputNonReasoning: usage.Int64(400),
			OutputReasoning: usage.Int64(25),
		},
	}
	cost := summarizeDashboardCost(1_500_000, usage.PriceCoverage{PricedAttempts: 1, TotalAttempts: 1})
	got := map[string]float64{}
	for _, kpi := range dashboardKPIs(totals, cost) {
		if !kpi.Known {
			t.Fatalf("kpi %q is unknown", kpi.Key)
		}
		got[kpi.Key] = kpi.Value
	}
	for key, want := range map[string]float64{
		"estimated_cost_micro_usd": 1_500_000,
		"tokens":                   775,
		// 三张 token 卡互斥且相加等于总量:输入(非缓存 100 + 缓存写 50)、
		// 输出(400+25)、缓存读 200 —— 150+425+200=775。
		"input_tokens":       150,
		"output_tokens":      425,
		"cache_tokens":       200,
		"active_seconds":     60,
		"total_seconds":      120,
		"sessions":           7,
		"total_messages":     90,
		"user_messages":      30,
		"requests":           11,
		"attempts":           13,
		"errors":             2,
		"retries":            3,
		"p95_latency_millis": 450,
	} {
		if got[key] != want {
			t.Fatalf("kpi %q = %v, want %v", key, got[key], want)
		}
	}
}

func TestDashboardKPIsMarksUnknownCostWithoutDroppingTheCard(t *testing.T) {
	items := dashboardKPIs(usage.DashboardKPIs{}, dashboardCost{})
	if len(items) == 0 || items[0].Key != "estimated_cost_micro_usd" {
		t.Fatalf("first kpi = %#v, want the cost card", items)
	}
	if items[0].Known || items[0].Value != 0 {
		t.Fatalf("unpriced cost kpi = %#v", items[0])
	}
}

func TestDashboardKPIsExposePricedSubtotalWithoutClaimingCompleteCoverage(t *testing.T) {
	cost := summarizeDashboardCost(1_250_000, usage.PriceCoverage{PricedAttempts: 9, TotalAttempts: 10})
	items := dashboardKPIs(usage.DashboardKPIs{}, cost)
	if items[0].Known || items[0].Value != 1_250_000 || cost.complete != nil {
		t.Fatalf("partial cost kpi = %#v summary=%#v", items[0], cost)
	}
}
