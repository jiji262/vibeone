package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// sentinelBucketOffset 让哨兵桶落在当天、但远离四条夹具调用所在的桶。
const sentinelBucketOffset = 10 * time.Hour

// 社区价行经补价改写后,增量重建出的桶(含近似统计)必须与整库重建逐行一致,
// 否则增量路径会留下与事实表对不上的近似金额。
func TestRepriceIncrementalBucketsCarryApproximateCoverage(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	if _, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	page, err := db.ListRepriceCandidates(ctx, usage.RepriceSelector{Unpriced: true,
		Sources: []string{string(pricing.CostSourceCommunity)}}, "", 10)
	if err != nil || len(page) != 3 {
		t.Fatalf("candidates = %d, %v", len(page), err)
	}
	page[0].CostMicroUSD, page[0].CostSource = usage.Int64(50), string(pricing.CostSourceCatalog)
	page[2].CostMicroUSD, page[2].CostCovered = usage.Int64(9), true
	page[2].CostFormula, page[2].CostUnknownReason = "litellm+base", ""
	page[2].CostSource = string(pricing.CostSourceCommunity)
	if count, err := db.ApplyRepricedAttempts(ctx, []usage.NetworkAttempt{page[0], page[2]}, nil); err != nil || count != 2 {
		t.Fatalf("apply = %d, %v", count, err)
	}
	incremental := dumpUsageBuckets(t, db)
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !slices.Equal(incremental, full) {
		t.Fatalf("incremental buckets differ from full rebuild:\nincremental=%v\nfull=%v", incremental, full)
	}
	dashboard, err := db.GetDashboard(ctx, latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	coverage := dashboard.PriceCoverage
	if coverage.PricedAttempts != 4 || coverage.ApproximateAttempts != 2 || coverage.ApproximateCostMicroUSD != 16 ||
		dashboard.EstimatedCostMicroUSD == nil || *dashboard.EstimatedCostMicroUSD != 166 {
		t.Fatalf("after reprice coverage = %#v cost = %v", coverage, dashboard.EstimatedCostMicroUSD)
	}
}

// 只重建受影响的桶:与这次重算无关的桶行原样保留;退回整库重建会把它清掉。
func TestApplyRepricedAttemptsLeavesUnrelatedBuckets(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	if _, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{}); err != nil {
		t.Fatal(err)
	}
	sentinel := latencyFilter().FromUTC.Add(sentinelBucketOffset)
	if _, err := db.db.Exec(`INSERT INTO usage_buckets (timezone,aggregation_version,bucket_start_utc,
		bucket_end_utc,source_tool,metrics_json,rebuilt_at) VALUES ('UTC',?,?,?,'sentinel','{}',0)`,
		defaultAggregationVersion, timestamp(sentinel), timestamp(sentinel.Add(30*time.Minute))); err != nil {
		t.Fatal(err)
	}
	page, err := db.ListRepriceCandidates(context.Background(),
		usage.RepriceSelector{Sources: []string{string(pricing.CostSourceCommunity)}}, "", 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("candidates = %d, %v", len(page), err)
	}
	page[0].CostMicroUSD = usage.Int64(41)
	if _, err := db.ApplyRepricedAttempts(context.Background(), page, nil); err != nil {
		t.Fatal(err)
	}
	if got := rowCountWhere(t, db, tablePredicate{table: "usage_buckets", where: "source_tool='sentinel'"}); got != 1 {
		t.Fatalf("unrelated bucket rows = %d, want 1 (reprice rebuilt the whole cache)", got)
	}
}
