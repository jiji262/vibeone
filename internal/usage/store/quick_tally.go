package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

// ReplaceQuickTally 原子替换一个来源的快速通道行。快速通道是 vibe-usage 式轻解析
// 的产物,让首扫几分钟内出数;完整管线按文件推进时,查询侧按 checkpoint 排除。
func (store *Store) ReplaceQuickTally(ctx context.Context, sourceTool string, rows []usage.QuickTallyRow) error {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM quick_tally WHERE source_tool=?`, sourceTool); err != nil {
		return fmt.Errorf("clear quick tally: %w", err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO quick_tally
		(path,source_tool,model,project,terminal,bucket_start,input_tokens,cache_read_tokens,
		 cache_write_tokens,output_tokens,reasoning_tokens,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(path,model,project,bucket_start) DO UPDATE SET
		input_tokens=input_tokens+excluded.input_tokens,
		cache_read_tokens=cache_read_tokens+excluded.cache_read_tokens,
		cache_write_tokens=cache_write_tokens+excluded.cache_write_tokens,
		output_tokens=output_tokens+excluded.output_tokens,
		reasoning_tokens=reasoning_tokens+excluded.reasoning_tokens,
		updated_at=excluded.updated_at`)
	if err != nil {
		return fmt.Errorf("prepare quick tally: %w", err)
	}
	defer statement.Close()
	now := timestamp(nowUTC())
	for _, row := range rows {
		if _, err := statement.ExecContext(ctx, row.Path, row.SourceTool, row.Model, row.Project,
			row.Terminal, timestamp(row.BucketStart.UTC()), row.InputTokens, row.CacheReadTokens,
			row.CacheWriteTokens, row.OutputTokens, row.ReasoningTokens, now); err != nil {
			return fmt.Errorf("insert quick tally: %w", err)
		}
	}
	return tx.Commit()
}

// ListCheckpointPaths 返回已被完整管线消化(有 checkpoint)的文件集合。
// 快速通道用它排除这些文件——精确数据已在事实表,重读浪费;查询侧本来就按
// checkpoint 排除其快速行,读了也不可见。
func (store *Store) ListCheckpointPaths(ctx context.Context) (map[string]struct{}, error) {
	rows, err := store.db.QueryContext(ctx,
		`SELECT DISTINCT path FROM collector_cursors WHERE path<>''`)
	if err != nil {
		return nil, fmt.Errorf("list checkpoint paths: %w", err)
	}
	defer rows.Close()
	paths := make(map[string]struct{})
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("scan checkpoint path: %w", err)
		}
		paths[path] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate checkpoint paths: %w", err)
	}
	return paths, nil
}

// quickTallyRows 读出仍未被完整管线覆盖的快速行,折成 cachedRow 并入 dashboard。
// 排除规则:该 path 已有任意 checkpoint 即让位(文件部分消化期间会短暂低估,可接受)。
func quickTallyRows(ctx context.Context, db sqlQueryer, filter usage.DashboardFilter,
	location *time.Location, version string) ([]cachedRow, error) {
	parts := []string{"q.bucket_start>=?", "q.bucket_start<?",
		`NOT EXISTS (SELECT 1 FROM collector_cursors c WHERE c.path=q.path)`}
	args := []any{timestamp(filter.FromUTC), timestamp(filter.ToUTC)}
	parts, args = appendSharedFilters(parts, args, filter, factColumns{source: "q.source_tool",
		model: "q.model", project: "q.project", terminal: "q.terminal"})
	rows, err := db.QueryContext(ctx, `SELECT q.source_tool,q.model,q.project,q.terminal,
		q.bucket_start,q.input_tokens,q.cache_read_tokens,q.cache_write_tokens,
		q.output_tokens,q.reasoning_tokens FROM quick_tally q WHERE `+joinAnd(parts), args...)
	if err != nil {
		return nil, fmt.Errorf("query quick tally: %w", err)
	}
	defer rows.Close()
	items := make([]cachedRow, 0)
	for rows.Next() {
		var item cachedRow
		var start, input, cacheRead, cacheWrite, output, reasoning int64
		if err := rows.Scan(&item.source, &item.model, &item.project, &item.terminal,
			&start, &input, &cacheRead, &cacheWrite, &output, &reasoning); err != nil {
			return nil, err
		}
		tokens := usage.TokenUsage{InputNonCached: usage.Int64(input), InputCacheRead: usage.Int64(cacheRead),
			InputCacheWrite: usage.Int64(cacheWrite), OutputNonReasoning: usage.Int64(output),
			OutputReasoning: usage.Int64(reasoning)}
		startAt := timeFromMicros(start)
		item.metrics = cachedBucketMetrics{MetricsVersion: cachedBucketMetricsVersion,
			Bucket: aggregate.Bucket{Source: item.source, Model: item.model, Project: item.project,
				Terminal: item.terminal, Timezone: filter.Timezone, Version: version,
				StartAt: startAt, TokenUsage: aggregateTokens(tokens)},
			Kpis: usage.DashboardKPIs{TokenUsage: tokens}}
		items = append(items, item)
	}
	return items, rows.Err()
}

func joinAnd(parts []string) string {
	out := parts[0]
	for _, part := range parts[1:] {
		out += " AND " + part
	}
	return out
}

var _ = sql.ErrNoRows
