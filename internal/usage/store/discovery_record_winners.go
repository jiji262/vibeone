package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/collector"
)

// 宽键驻留成整数, 见 migrations/007。scope 是 (source_id,index_version,parser_version),
// path 单独一维 —— 两者在 winners 上都是逐行重复的常量串, 驻留后每行省约 200 字节,
// path_idx 更是从约 200 字节降到约 12 字节。
const internDiscoveryScopeSQL = `INSERT OR IGNORE INTO discovery_scopes
	(source_id,index_version,parser_version) VALUES (?,?,?)`

const selectDiscoveryScopeSQL = `SELECT scope_id FROM discovery_scopes
	WHERE source_id=? AND index_version=? AND parser_version=?`

func internDiscoveryScope(ctx context.Context, tx *sql.Tx,
	scope collector.DiscoveryIndexScope,
) (int64, error) {
	if _, err := tx.ExecContext(ctx, internDiscoveryScopeSQL,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return 0, fmt.Errorf("intern discovery scope: %w", err)
	}
	var scopeID int64
	err := tx.QueryRowContext(ctx, selectDiscoveryScopeSQL,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion).Scan(&scopeID)
	if err != nil {
		return 0, fmt.Errorf("resolve discovery scope: %w", err)
	}
	return scopeID, nil
}

func rebuildDiscoveryWinners(ctx context.Context, tx *sql.Tx,
	scope collector.DiscoveryIndexScope,
) error {
	scopeID, err := internDiscoveryScope(ctx, tx, scope)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM discovery_winners WHERE scope_id=?`, scopeID); err != nil {
		return fmt.Errorf("clear discovery record winners: %w", err)
	}
	if _, err := tx.ExecContext(ctx, internDiscoveryWinnerPathsSQL,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return fmt.Errorf("intern discovery winner paths: %w", err)
	}
	if _, err := tx.ExecContext(ctx, rebuildDiscoveryWinnersSQL, scopeID,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return fmt.Errorf("rebuild discovery record winners: %w", err)
	}
	return nil
}

// 先把本 scope 下所有活跃代际的路径驻留, 之后 rebuild 只做整数 JOIN。
const internDiscoveryWinnerPathsSQL = `INSERT OR IGNORE INTO discovery_scope_paths(path)
	SELECT DISTINCT generations.path
	FROM discovery_active_generations active
	JOIN discovery_record_generations generations ON generations.generation_id=active.generation_id
	WHERE active.source_id=? AND active.index_version=? AND active.parser_version=?`

const rebuildDiscoveryWinnersSQL = `INSERT INTO discovery_winners(
	scope_id,record_key,generation_id,path_id,line_number,end_offset,score)
	SELECT ?,record_key,generation_id,path_id,line_number,end_offset,score
	FROM (
		SELECT entries.record_key,generations.generation_id,paths.path_id,
			entries.line_number,entries.end_offset,entries.score,
			ROW_NUMBER() OVER(PARTITION BY entries.record_key
				ORDER BY entries.score DESC,generations.path ASC,entries.line_number ASC) AS rank
		FROM discovery_active_generations active
		JOIN discovery_record_generations generations ON generations.generation_id=active.generation_id
		JOIN discovery_record_entries entries ON entries.generation_id=active.generation_id
		JOIN discovery_scope_paths paths ON paths.path=generations.path
		WHERE active.source_id=? AND active.index_version=? AND active.parser_version=?
	) ranked WHERE rank=1`
