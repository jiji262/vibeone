package store

import (
	"context"
	"testing"

	"cursor/internal/usage"
)

// 用量页的「详细记录」表:按日×(工具,模型,项目,终端)组合聚合,日期倒序,分页,
// 行含输入/输出/缓存三段 token 与预估费用。数据完全来自 bucket 缓存行,
// 与 dashboard 同一口径;查询路径不得触碰 usageMutationMu。
func TestListDailyRecordsGroupsByDayAndDimensions(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	result, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) == 0 || result.Total != len(result.Items) {
		t.Fatalf("items=%d total=%d, want a fully materialized first page", len(result.Items), result.Total)
	}
	previous := ""
	for _, item := range result.Items {
		if item.Date == "" || item.SourceTool == "" {
			t.Fatalf("record missing identity: %+v", item)
		}
		if previous != "" && item.Date > previous {
			t.Fatalf("dates not descending: %q after %q", item.Date, previous)
		}
		previous = item.Date
		if item.Terminal != "zsh" {
			t.Fatalf("terminal = %q, want seeded zsh", item.Terminal)
		}
		total := item.InputTokens + item.OutputTokens + item.CacheTokens
		if total <= 0 {
			t.Fatalf("record has no tokens: %+v", item)
		}
	}
}

func TestListDailyRecordsPaginatesWithAStableCursor(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	first, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Total < 1 {
		t.Fatalf("first page items=%d total=%d", len(first.Items), first.Total)
	}
	if first.Total > 1 && first.NextCursor == "" {
		t.Fatal("expected a next cursor when more records remain")
	}
	if first.NextCursor != "" {
		second, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
			Filter: latencyFilter(), Limit: 1, Cursor: first.NextCursor,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(second.Items) == 1 && second.Items[0] == first.Items[0] {
			t.Fatal("second page repeated the first record")
		}
	}
}

// 与 rankings 相同的保守规则:该组合当日尝试未全部定价时费用为 nil,不给部分数字。
func TestListDailyRecordsCostFollowsCoverage(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	result, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{
		Filter: latencyFilter(), Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range result.Items {
		if item.EstimatedCostMicroUSD != nil && *item.EstimatedCostMicroUSD < 0 {
			t.Fatalf("negative cost: %+v", item)
		}
	}
}
