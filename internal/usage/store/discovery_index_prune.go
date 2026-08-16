package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/collector"
)

const discoveryKeepTable = `temp.discovery_index_keep_paths`

type discoveryPruneInput struct {
	scope collector.DiscoveryIndexScope
	paths []string
}

func pruneDiscoveryEntries(ctx context.Context, tx *sql.Tx, input discoveryPruneInput) error {
	if err := prepareDiscoveryKeepTable(ctx, tx, input.paths); err != nil {
		return err
	}
	const query = `DELETE FROM discovery_index
		WHERE source_id=? AND index_version=? AND parser_version=?
		AND NOT EXISTS (SELECT 1 FROM temp.discovery_index_keep_paths keep WHERE keep.path=discovery_index.path)`
	indexResult, err := tx.ExecContext(ctx, query, input.scope.SourceID, input.scope.IndexVersion,
		input.scope.ParserVersion)
	if err != nil {
		return fmt.Errorf("prune discovery index: %w", err)
	}
	const active = `DELETE FROM discovery_active_generations
		WHERE source_id=? AND index_version=? AND parser_version=?
		AND NOT EXISTS (SELECT 1 FROM temp.discovery_index_keep_paths keep
			WHERE keep.path=discovery_active_generations.path)`
	activeResult, err := tx.ExecContext(ctx, active, input.scope.SourceID, input.scope.IndexVersion,
		input.scope.ParserVersion)
	if err != nil {
		return fmt.Errorf("prune active discovery generations: %w", err)
	}
	// 零删除的 prune 是每次 Discover 的常态:投影没有任何输入变化,跳过整
	// scope winners 重建(30 万行级)。新摄入侧的重建由记录提交路径
	// (discovery_record_activation)负责,与这里无关。代际 GC 必须无条件跑:
	// 它清理的是中断残留的 staging 代际,与本轮是否删了路径无关——恢复路径
	// 的 manifest 复用校验依赖这个清理(索引级 DELETE,零残留时是空操作)。
	if pruneDeletedRows(indexResult) || pruneDeletedRows(activeResult) {
		if err := rebuildDiscoveryWinners(ctx, tx, input.scope); err != nil {
			return err
		}
	}
	if err := collectDiscoveryRecordGenerations(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.discovery_index_keep_paths`); err != nil {
		return fmt.Errorf("clear discovery keep paths: %w", err)
	}
	return nil
}

// pruneDeletedRows 读取 DELETE 影响行数;驱动不支持时保守当作「有删除」,
// 宁可多重建一次也不能漏重建。
func pruneDeletedRows(result sql.Result) bool {
	affected, err := result.RowsAffected()
	return err != nil || affected > 0
}

func prepareDiscoveryKeepTable(ctx context.Context, tx *sql.Tx, paths []string) error {
	const create = `CREATE TEMP TABLE IF NOT EXISTS discovery_index_keep_paths(
		path TEXT PRIMARY KEY) WITHOUT ROWID`
	if _, err := tx.ExecContext(ctx, create); err != nil {
		return fmt.Errorf("create discovery keep paths: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.discovery_index_keep_paths`); err != nil {
		return fmt.Errorf("reset discovery keep paths: %w", err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO temp.discovery_index_keep_paths(path) VALUES(?)`)
	if err != nil {
		return fmt.Errorf("prepare discovery keep path: %w", err)
	}
	defer statement.Close()
	for _, path := range paths {
		if _, err := statement.ExecContext(ctx, path); err != nil {
			return fmt.Errorf("insert discovery keep path: %w", err)
		}
	}
	return nil
}
