package store

import (
	"context"
	"encoding/json"
	"testing"
)

// 近似部分从桶缓存一路带到 Dashboard:总览、30 分钟桶、排行与请求明细同一口径,
// 且近似金额已含在已知费用里(不是另一笔)。
func TestDashboardReportsApproximateCoverage(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	coverage := dashboard.PriceCoverage
	if coverage.TotalAttempts != 4 || coverage.PricedAttempts != 3 || dashboard.KnownCostMicroUSD != 147 {
		t.Fatalf("coverage = %#v known = %d", coverage, dashboard.KnownCostMicroUSD)
	}
	if coverage.ApproximateAttempts != 2 || coverage.ApproximateCostMicroUSD != 47 {
		t.Fatalf("approximate = %d/%d, want 2/47", coverage.ApproximateAttempts, coverage.ApproximateCostMicroUSD)
	}
	first := dashboard.ThirtyMinuteBuckets[0].PriceCoverage
	if first.ApproximateAttempts != 1 || first.ApproximateCostMicroUSD != 40 {
		t.Fatalf("first bucket approximate = %#v", first)
	}
	detail, err := db.GetRequest(context.Background(), "request-approx-b", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := detail.Summary.PriceCoverage; got.ApproximateAttempts != 1 || got.ApproximateCostMicroUSD != 7 {
		t.Fatalf("request detail approximate = %#v", got)
	}
}

// 升版本号不能让 v3 行的已知费用退回 v2 的读法;v3 行没有近似字段,读出来是 0。
func TestCachedMetricsV3StaysReadableAfterVersionBump(t *testing.T) {
	raw := `{"metricsVersion":3,"bucket":{"KnownCostMicroUSD":7},` +
		`"priceCoverage":{"pricedAttempts":1,"totalAttempts":1},"knownCostMicroUsd":42}`
	var metrics cachedBucketMetrics
	if err := json.Unmarshal([]byte(raw), &metrics); err != nil {
		t.Fatal(err)
	}
	if got := knownCostForCachedMetrics(metrics); got != 42 {
		t.Fatalf("v3 known cost = %d, want 42", got)
	}
	if metrics.PriceCoverage.ApproximateAttempts != 0 || metrics.PriceCoverage.ApproximateCostMicroUSD != 0 {
		t.Fatalf("v3 approximate = %#v", metrics.PriceCoverage)
	}
	legacy := cachedBucketMetrics{MetricsVersion: 2}
	legacy.Bucket.KnownCostMicroUSD = 7
	if got := knownCostForCachedMetrics(legacy); got != 7 {
		t.Fatalf("v2 known cost = %d, want 7", got)
	}
	if cachedBucketMetricsVersion <= knownCostFieldMetricsVersion {
		t.Fatalf("metrics version %d must stay above %d", cachedBucketMetricsVersion, knownCostFieldMetricsVersion)
	}
}
