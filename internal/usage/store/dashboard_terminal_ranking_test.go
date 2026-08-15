package store

import (
	"context"
	"testing"
)

// 用量页的「终端分布」卡需要第四个排行维度;此前 rankingsFromCachedRows 只投影
// tool/model/project,终端只作为筛选条件存在,分布卡拿不到数据。
func TestDashboardRankingsIncludeTerminals(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)

	dashboard, err := db.GetDashboard(context.Background(), latencyFilter(), QueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	terminalKeys := map[string]bool{}
	for _, ranking := range dashboard.Rankings {
		counts[ranking.Dimension]++
		if ranking.Dimension == "terminal" {
			terminalKeys[ranking.Key] = true
		}
	}
	for _, dimension := range []string{"tool", "model", "project", "terminal"} {
		if counts[dimension] == 0 {
			t.Fatalf("rankings missing dimension %q: %v", dimension, counts)
		}
	}
	if !terminalKeys["zsh"] {
		t.Fatalf("terminal rankings = %v, want the seeded terminal id zsh", terminalKeys)
	}
}
