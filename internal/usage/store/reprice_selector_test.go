package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// 四类重算范围各自只选中自己的行,组合时取并集;空选择器不选任何行。
func TestListRepriceCandidatesSelectorRanges(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	community := string(pricing.CostSourceCommunity)
	cases := []struct {
		name     string
		selector usage.RepriceSelector
		want     []string
	}{
		{"empty", usage.RepriceSelector{}, nil},
		{"unpriced", usage.RepriceSelector{Unpriced: true}, []string{"attempt-unpriced"}},
		{"community", usage.RepriceSelector{Sources: []string{community}},
			[]string{"attempt-approx-a", "attempt-approx-b"}},
		{"startup", usage.RepriceSelector{Unpriced: true, Sources: []string{community}},
			[]string{"attempt-approx-a", "attempt-approx-b", "attempt-unpriced"}},
		{"corrections", usage.RepriceSelector{SnapshotIDs: []string{pricingSnapshotFact().ID}},
			[]string{"attempt-exact"}},
		{"snapshot model", usage.RepriceSelector{SnapshotModels: []usage.SnapshotModel{exactSnapshotModel()}},
			[]string{"attempt-exact"}},
	}
	for _, item := range cases {
		page, err := db.ListRepriceCandidates(context.Background(), item.selector, "", 10)
		if err != nil {
			t.Fatalf("%s: %v", item.name, err)
		}
		if got := repriceCandidateIDs(page); !slices.Equal(got, item.want) {
			t.Fatalf("%s: ids = %v, want %v", item.name, got, item.want)
		}
	}
}

// 四类范围取并集后仍按调用时间分页,游标仍是上一页最后一条的 attempt id。
// attempt-exact(+5m)排在 attempt-approx-a(+10m)之前;按 attempt id 分页它会排到第三。
func TestListRepriceCandidatesPagesAllRangesByCallTime(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	selector := usage.RepriceSelector{Unpriced: true, Sources: []string{string(pricing.CostSourceCommunity)},
		SnapshotModels: []usage.SnapshotModel{exactSnapshotModel()}}
	var seen []string
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), selector, afterID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		seen = append(seen, page[0].ID)
		afterID = page[0].ID
	}
	want := []string{"attempt-exact", "attempt-approx-a", "attempt-approx-b", "attempt-unpriced"}
	if !slices.Equal(seen, want) {
		t.Fatalf("paged ids = %v, want %v", seen, want)
	}
}

// 带上按来源选行后,仍顺着请求时间索引走、不对全部候选排序(判据同 Batch 1 的
// TestRepriceCandidateQueryWalksRequestTimeIndex)。
func TestRepriceCandidateQueryBySourceWalksRequestTimeIndex(t *testing.T) {
	db := openTestStore(t)
	condition, args := repriceCondition(usage.RepriceSelector{Unpriced: true,
		Sources: []string{string(pricing.CostSourceCommunity)}})
	cursor := repriceCursor{startedAt: 1, requestID: "request", attemptID: "attempt"}
	for _, item := range []repriceCursor{{}, cursor} {
		statement, statementArgs := repriceCandidateQuery(condition, args, item, defaultRepriceListLimit)
		plan := explainQueryPlan(t, db, statement, statementArgs)
		if !strings.Contains(plan, "logical_requests_time_id_idx") || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("reprice candidate plan sorts every candidate:\n%s", plan)
		}
	}
}

// 写回重算结果时来源跟着冻结价一起改:社区价行被精选表接管后必须变成 catalog。
func TestApplyRepricedAttemptsWritesCostSource(t *testing.T) {
	db := openTestStore(t)
	seedCostSourceFacts(t, db)
	page, err := db.ListRepriceCandidates(context.Background(),
		usage.RepriceSelector{Sources: []string{string(pricing.CostSourceCommunity)}}, "", 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("candidates = %#v, %v", page, err)
	}
	repriced := page[0]
	repriced.CostMicroUSD = usage.Int64(55)
	repriced.CostSource = string(pricing.CostSourceCatalog)
	if count, err := db.ApplyRepricedAttempts(context.Background(), []usage.NetworkAttempt{repriced}, nil); err != nil || count != 1 {
		t.Fatalf("apply = %d, %v", count, err)
	}
	assertCostSource(t, db, repriced.ID, string(pricing.CostSourceCatalog))
}

// exactSnapshotModel 是 seedCostSourceFacts 里 attempt-exact 的 (快照, 原始模型名)。
func exactSnapshotModel() usage.SnapshotModel {
	return usage.SnapshotModel{SnapshotID: pricingSnapshotFact().ID, Model: "gpt-5"}
}
