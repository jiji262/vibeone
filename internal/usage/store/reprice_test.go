package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 重定价通道契约:未定价行可被分页列出;写回后 attempt 冻结价更新、快照落库,
// 且已注册的桶缓存同事务重建(桶里的 cost 是快照拷贝,不重建就"价变桶没变")。
func TestRepriceRoundTripUpdatesAttemptAndBuckets(t *testing.T) {
	db := openTestStore(t)
	at := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	batch := mergeEvidenceBatch(at)
	// 会话事实不携带费用,会把所在 30 分钟桶的费用覆盖率判为未知;
	// 把会话起点挪出请求所在桶,让断言聚焦「重定价后桶费用可见」。
	batch.Sessions[0].StartedAt = at.Add(-2 * time.Hour)
	batch.Sessions[0].EndedAt = at.Add(-2 * time.Hour)
	if err := db.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	// 注册桶缓存(模拟 dashboard 已打开过),此时 attempt 无价,桶 cost 为空。
	filter := usage.DashboardFilter{FromUTC: at.Add(-time.Hour), ToUTC: at.Add(time.Hour), Timezone: "UTC"}
	if _, err := db.GetDashboard(context.Background(), filter, QueryOptions{}); err != nil {
		t.Fatal(err)
	}

	unpriced, err := db.ListRepriceCandidates(context.Background(), usage.RepriceSelector{Unpriced: true}, "", 10)
	if err != nil || len(unpriced) != 1 || unpriced[0].ID != "attempt-merge" {
		t.Fatalf("unpriced = %#v, %v", unpriced, err)
	}

	repriced := unpriced[0]
	repriced.CostMicroUSD = usage.Int64(1_500_000)
	repriced.CostCovered = true
	repriced.CostFormula = "base"
	repriced.CostUnknownReason = ""
	repriced.PricingSnapshotID = "sha256:0000000000000000000000000000000000000000000000000000000000000001"
	snapshot := usage.PricingSnapshot{ID: repriced.PricingSnapshotID, Version: "reprice-test",
		EffectiveAt: at, CatalogJSON: `{"entry":"test"}`}
	count, err := db.ApplyRepricedAttempts(context.Background(),
		[]usage.NetworkAttempt{repriced}, []usage.PricingSnapshot{snapshot})
	if err != nil || count != 1 {
		t.Fatalf("apply repriced = %d, %v", count, err)
	}

	// attempt 冻结价已更新,不再出现在未定价列表里。
	remaining, err := db.ListRepriceCandidates(context.Background(), usage.RepriceSelector{Unpriced: true}, "", 10)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("remaining unpriced = %#v, %v", remaining, err)
	}
	// 桶缓存同事务重建后,dashboard 顶部费用立即反映新价。
	dashboard, err := db.GetDashboard(context.Background(), filter, QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dashboard.EstimatedCostMicroUSD == nil || *dashboard.EstimatedCostMicroUSD != 1_500_000 {
		t.Fatalf("dashboard cost after reprice = %#v", dashboard.EstimatedCostMicroUSD)
	}
}

func TestApplyRepricedAttemptsIsNoopForEmptyInput(t *testing.T) {
	db := openTestStore(t)
	count, err := db.ApplyRepricedAttempts(context.Background(), nil, nil)
	if err != nil || count != 0 {
		t.Fatalf("empty apply = %d, %v", count, err)
	}
}
