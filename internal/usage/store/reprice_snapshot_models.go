package store

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"cursor/internal/usage"
)

// 已定价行按 (快照, 原始模型名) 分组;每次启动补价读一遍,结果只有快照数 × 模型数那么多行。
const pricedSnapshotModelsQuery = `SELECT a.pricing_snapshot_id,a.model FROM network_attempts a
	WHERE a.pricing_snapshot_id IS NOT NULL AND a.cost_covered=1
	GROUP BY a.pricing_snapshot_id,a.model ORDER BY a.pricing_snapshot_id,a.model`

// ListPricedSnapshotModels 列出已定价行引用的每个 (定价快照, 原始模型名)。
// 同一快照可能既被按原名定价的行引用,也被经用户别名定价的行引用;精选价修正要能分开判定。
func (store *Store) ListPricedSnapshotModels(ctx context.Context) ([]usage.SnapshotModel, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	rows, err := store.db.QueryContext(ctx, pricedSnapshotModelsQuery)
	if err != nil {
		return nil, fmt.Errorf("list priced snapshot models: %w", err)
	}
	defer rows.Close()
	models := make([]usage.SnapshotModel, 0)
	for rows.Next() {
		var item usage.SnapshotModel
		if err := rows.Scan(&item.SnapshotID, &item.Model); err != nil {
			return nil, fmt.Errorf("scan priced snapshot model: %w", err)
		}
		models = append(models, item)
	}
	return models, rows.Err()
}

// snapshotModelCondition 把 (快照, 模型名) 列表拼成 OR 条件;去重并排序,保证语句稳定。
func snapshotModelCondition(items []usage.SnapshotModel) (string, []any) {
	unique := make(map[usage.SnapshotModel]struct{}, len(items))
	for _, item := range items {
		unique[item] = struct{}{}
	}
	keys := make([]usage.SnapshotModel, 0, len(unique))
	for item := range unique {
		keys = append(keys, item)
	}
	sort.Slice(keys, func(left, right int) bool {
		if keys[left].SnapshotID != keys[right].SnapshotID {
			return keys[left].SnapshotID < keys[right].SnapshotID
		}
		return keys[left].Model < keys[right].Model
	})
	terms := make([]string, 0, len(keys))
	args := make([]any, 0, 2*len(keys))
	for _, item := range keys {
		terms = append(terms, "(a.pricing_snapshot_id=? AND a.model=?)")
		args = append(args, item.SnapshotID, item.Model)
	}
	return strings.Join(terms, " OR "), args
}
