package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"cursor/internal/usage"
)

// defaultRepriceListLimit 是调用方没给页大小时的默认值。
const defaultRepriceListLimit = 1000

// 计价字段都在维度表里,先圈出命中的维度再按编号筛行:不为每一行去查维度文本。
const (
	unpricedAttemptCondition = `(a.cost_micro_usd IS NULL AND a.attempt_dim IN
		(SELECT d.id FROM attempt_dims d WHERE d.cost_covered=0))`
	attemptDimCondition = "a.attempt_dim IN (SELECT d.id FROM attempt_dims d WHERE %s)"
)

// 只列出至少被一条已定价 attempt 引用的快照。
const referencedPricingSnapshotsQuery = `SELECT p.id,p.version,p.effective_at,p.catalog_json,p.source_url,p.created_at
	FROM pricing_snapshots p WHERE p.id IN (SELECT a.pricing_snapshot_id FROM ` + usedAttemptDims + `
	WHERE a.cost_covered=1) ORDER BY p.id`

// ListRepriceCandidates 按调用时间分页取回选择器命中的 attempts,作为重定价输入;
// afterID 是上一页最后一条的 attempt id,空串从头开始。
// 摄入冻结价策略(ingest_merge)决定了历史补价必须走独立通道:定价引擎或目录升级后,
// 存量行只能由这条路自愈。选择器为空时不取任何行。
func (store *Store) ListRepriceCandidates(ctx context.Context, selector usage.RepriceSelector,
	afterID string, limit int) ([]usage.NetworkAttempt, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	condition, args := repriceCondition(selector)
	if condition == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultRepriceListLimit
	}
	cursor, err := store.repriceCursorAfter(ctx, afterID)
	if err != nil {
		return nil, err
	}
	query, args := repriceCandidateQuery(condition, args, cursor, limit)
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list reprice candidates: %w", err)
	}
	defer rows.Close()
	attempts := make([]usage.NetworkAttempt, 0, limit)
	for rows.Next() {
		attempt, err := scanAttemptFrom(rows, nil)
		if err != nil {
			return nil, fmt.Errorf("scan reprice candidate: %w", err)
		}
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
}

// repriceCondition 把重算范围拼成并集:未定价 / 指定价格来源 / 指定定价快照 / 指定 (快照, 模型名)。
// 全部为空时返回空串,ListRepriceCandidates 直接给空页。这里只拼条件,分页与排序由 repriceCandidateQuery 负责。
func repriceCondition(selector usage.RepriceSelector) (string, []any) {
	dims := make([]string, 0, 3)
	var args []any
	if sources := uniqueStrings(selector.Sources); len(sources) > 0 {
		dims = append(dims, "d.cost_source IN ("+placeholders(len(sources))+")")
		args = append(args, stringArgs(sources)...)
	}
	if ids := uniqueStrings(selector.SnapshotIDs); len(ids) > 0 {
		dims = append(dims, "d.pricing_snapshot_id IN ("+placeholders(len(ids))+")")
		args = append(args, stringArgs(ids)...)
	}
	if len(selector.SnapshotModels) > 0 {
		condition, modelArgs := snapshotModelCondition(selector.SnapshotModels)
		dims = append(dims, condition)
		args = append(args, modelArgs...)
	}
	parts := make([]string, 0, 2)
	if selector.Unpriced {
		parts = append(parts, unpricedAttemptCondition)
	}
	if len(dims) > 0 {
		parts = append(parts, fmt.Sprintf(attemptDimCondition, strings.Join(dims, " OR ")))
	}
	return strings.Join(parts, " OR "), args
}

// ListReferencedPricingSnapshots 列出被已定价 attempts 引用的定价快照,供精选价修正判定。
func (store *Store) ListReferencedPricingSnapshots(ctx context.Context) ([]usage.PricingSnapshot, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("usage store is closed")
	}
	rows, err := store.db.QueryContext(ctx, referencedPricingSnapshotsQuery)
	if err != nil {
		return nil, fmt.Errorf("list referenced pricing snapshots: %w", err)
	}
	defer rows.Close()
	snapshots := make([]usage.PricingSnapshot, 0)
	for rows.Next() {
		var snapshot usage.PricingSnapshot
		var effectiveAt, createdAt int64
		if err := rows.Scan(&snapshot.ID, &snapshot.Version, &effectiveAt, &snapshot.CatalogJSON,
			&snapshot.SourceURL, &createdAt); err != nil {
			return nil, fmt.Errorf("scan pricing snapshot: %w", err)
		}
		snapshot.EffectiveAt, snapshot.CreatedAt = timeFromMicros(effectiveAt), timeFromMicros(createdAt)
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, rows.Err()
}

// ApplyRepricedAttempts 在一个事务内写回冻结价、落定价快照,并只重建受影响的桶缓存。
// 桶里的 cost 是重建时刻的快照拷贝,不重建就会「价变了桶没变」;补价逐页提交,
// 若每页都整库重建,成本会放大成「页数 × 全量」。attempts 只应包含真的定出价的行。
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
	plan, err := store.planBucketCacheChangesTx(ctx, tx, usage.IngestBatch{Attempts: attempts})
	if err != nil {
		return 0, err
	}
	if err := ingestPricingSnapshots(ctx, tx, snapshots); err != nil {
		return 0, err
	}
	updated, err := updateAttemptPrices(ctx, tx, attempts)
	if err != nil {
		return 0, err
	}
	if updated > 0 {
		if err := store.rebuildAffectedBucketCachesTx(ctx, tx, plan); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

// updateAttemptPrices 只替换冻结价那几列;attempt 的其余内容以库里现状为准,已删掉的跳过。
func updateAttemptPrices(ctx context.Context, tx *sql.Tx, attempts []usage.NetworkAttempt) (int, error) {
	writer := newFactWriter(tx)
	updated := 0
	for _, attempt := range attempts {
		stored, err := queryAttempt(ctx, tx, attempt.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return updated, fmt.Errorf("locate attempt %s to reprice: %w", attempt.ID, err)
		}
		stored.CostMicroUSD, stored.CostCovered = attempt.CostMicroUSD, attempt.CostCovered
		stored.CostFormula, stored.CostUnknownReason = attempt.CostFormula, attempt.CostUnknownReason
		stored.PricingSnapshotID, stored.CostSource = attempt.PricingSnapshotID, attempt.CostSource
		changed, err := writer.repriceAttempt(ctx, stored)
		if err != nil {
			return updated, fmt.Errorf("reprice attempt %s: %w", attempt.ID, err)
		}
		if changed {
			updated++
		}
	}
	return updated, nil
}
