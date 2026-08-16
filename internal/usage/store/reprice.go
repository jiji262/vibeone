package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// ListUnpricedAttempts 按 id 游标分页取回 cost 未覆盖的 attempts,作重定价输入。
// 摄入冻结价策略(ingest_merge)决定了历史补价必须走独立通道:定价引擎或目录
// 升级后,存量的 canonical_usage_unknown 行只能由这条路自愈。
func (store *Store) ListUnpricedAttempts(ctx context.Context, afterID string, limit int) ([]usage.NetworkAttempt, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	if limit <= 0 {
		limit = 1000
	}
	query := "SELECT " + attemptColumns + ` FROM network_attempts a
		WHERE a.cost_covered=0 AND a.cost_micro_usd IS NULL AND a.id>?
		ORDER BY a.id LIMIT ?`
	rows, err := store.db.QueryContext(ctx, query, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list unpriced attempts: %w", err)
	}
	defer rows.Close()
	attempts := make([]usage.NetworkAttempt, 0, limit)
	for rows.Next() {
		attempt, err := scanAttemptFrom(rows, nil)
		if err != nil {
			return nil, fmt.Errorf("scan unpriced attempt: %w", err)
		}
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
}

// ApplyRepricedAttempts 一个事务内写回冻结价、落定价快照,并全量重建已注册的
// 桶缓存——桶里的 cost 是重建时刻的快照拷贝,不重建就会「价变了桶没变」。
// attempts 只应包含真的定出价的行。
func (store *Store) ApplyRepricedAttempts(ctx context.Context, attempts []usage.NetworkAttempt, snapshots []usage.PricingSnapshot) (int, error) {
	if store == nil || store.db == nil {
		return 0, fmt.Errorf("usage store is closed")
	}
	if len(attempts) == 0 {
		return 0, nil
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return 0, err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := ingestPricingSnapshots(ctx, tx, snapshots); err != nil {
		return 0, err
	}
	updated, err := updateAttemptPrices(ctx, tx, attempts)
	if err != nil {
		return 0, err
	}
	if updated > 0 {
		if err := store.rebuildRegisteredBucketCachesTx(ctx, tx); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

func updateAttemptPrices(ctx context.Context, tx *sql.Tx, attempts []usage.NetworkAttempt) (int, error) {
	const query = `UPDATE network_attempts SET cost_micro_usd=?, cost_covered=?,
		cost_formula=?, cost_unknown_reason=?, pricing_snapshot_id=? WHERE id=?`
	updated := 0
	for _, attempt := range attempts {
		result, err := tx.ExecContext(ctx, query, nullableInt(attempt.CostMicroUSD),
			boolInt(attempt.CostCovered), attempt.CostFormula, attempt.CostUnknownReason,
			nullableText(attempt.PricingSnapshotID), attempt.ID)
		if err != nil {
			return updated, fmt.Errorf("reprice attempt %s: %w", attempt.ID, err)
		}
		if affected, err := result.RowsAffected(); err == nil {
			updated += int(affected)
		}
	}
	return updated, nil
}
