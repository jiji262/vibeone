package store

import (
	"context"
	"strings"
	"testing"
)

// 真机教训:quick 合成的 NOT EXISTS 按 path 反查 collector_cursors,无索引时
// 1.4 万 × 7 千行的相关子查询要 39.9s,首扫完成后 dashboard 直接超时。
// 查询计划必须命中 path 索引,回归为全表扫描就是这个故障重演。
func TestQuickTallyExclusionUsesThePathIndex(t *testing.T) {
	db := openTestStore(t)
	rows, err := db.db.QueryContext(context.Background(), `EXPLAIN QUERY PLAN
		SELECT COUNT(*) FROM quick_tally q
		WHERE NOT EXISTS (SELECT 1 FROM collector_cursors c WHERE c.path=q.path)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if !strings.Contains(plan, "collector_cursors_path_idx") {
		t.Fatalf("exclusion subquery does not use the path index:\n%s", plan)
	}
}
