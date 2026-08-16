package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/collector"
)

func (repository *DiscoveryIndexRepository) LoadWinnerPage(ctx context.Context,
	query collector.DiscoveryWinnerQuery,
) ([]collector.DiscoveryRecord, error) {
	if err := repository.ready(ctx); err != nil {
		return nil, err
	}
	if err := collector.ValidateDiscoveryWinnerQuery(query); err != nil {
		return nil, err
	}
	rows, err := repository.store.db.QueryContext(ctx, discoveryWinnerPageSQL,
		query.SourceID, query.IndexVersion, query.ParserVersion, query.Path,
		query.AfterLine, query.EndOffset, query.EndOffset, query.Limit)
	if err != nil {
		return nil, fmt.Errorf("load discovery winner page: %w", err)
	}
	records, err := scanDiscoveryWinnerPage(rows)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (repository *DiscoveryIndexRepository) WinnerDigest(ctx context.Context,
	query collector.DiscoveryWinnerQuery,
) (string, error) {
	if err := repository.ready(ctx); err != nil {
		return "", err
	}
	if err := collector.ValidateDiscoveryWinnerQuery(query); err != nil {
		return "", err
	}
	// O(1) 聚合指纹(agg1:count-sumLine-sumOffset-sumScore),取代逐行读+SHA。
	// 旧算法每次 skip 要分页读出该文件全部 winner 行再散列——大会话文件上万行,
	// 真机实测十几秒/文件,5800 个文件的"跳过"比重扫还慢。聚合在索引内完成,
	// 对行增删/胜者切换/行号或偏移变化都敏感。旧 sha 格式的存量 checkpoint 由
	// collector 侧升级信任(见 claude 的 winnerStateMatches)。
	row := repository.store.db.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(w.line_number),0), COALESCE(SUM(w.end_offset),0), COALESCE(SUM(w.score),0)
		FROM discovery_winners w
		JOIN discovery_scopes scopes ON scopes.scope_id=w.scope_id
		JOIN discovery_scope_paths paths ON paths.path_id=w.path_id
		WHERE scopes.source_id=? AND scopes.index_version=? AND scopes.parser_version=?
			AND paths.path=? AND (?=0 OR w.end_offset<=?)`,
		query.SourceID, query.IndexVersion, query.ParserVersion,
		query.Path, query.EndOffset, query.EndOffset)
	var count, sumLine, sumOffset, sumScore int64
	if err := row.Scan(&count, &sumLine, &sumOffset, &sumScore); err != nil {
		return "", fmt.Errorf("aggregate discovery winner fingerprint: %w", err)
	}
	return fmt.Sprintf("agg1:%d-%d-%d-%d", count, sumLine, sumOffset, sumScore), nil
}

const discoveryWinnerPageSQL = `SELECT entries.ordinal,winners.record_key,winners.end_offset,
	winners.line_number,winners.score FROM discovery_winners winners
	JOIN discovery_scopes scopes ON scopes.scope_id=winners.scope_id
	JOIN discovery_scope_paths paths ON paths.path_id=winners.path_id
	JOIN discovery_record_entries entries ON entries.generation_id=winners.generation_id
		AND entries.record_key=winners.record_key AND entries.line_number=winners.line_number
		AND entries.end_offset=winners.end_offset AND entries.score=winners.score
	WHERE scopes.source_id=? AND scopes.index_version=? AND scopes.parser_version=?
		AND paths.path=? AND winners.line_number>? AND (?=0 OR winners.end_offset<=?)
	ORDER BY winners.line_number,winners.record_key LIMIT ?`

func scanDiscoveryWinnerPage(rows *sql.Rows) ([]collector.DiscoveryRecord, error) {
	defer rows.Close()
	records := make([]collector.DiscoveryRecord, 0)
	for rows.Next() {
		var record collector.DiscoveryRecord
		if err := rows.Scan(&record.Ordinal, &record.Key, &record.EndOffset,
			&record.LineNumber, &record.Score); err != nil {
			return nil, fmt.Errorf("scan discovery winner page: %w", err)
		}
		if err := collector.ValidateDiscoveryRecord(record); err != nil {
			return nil, fmt.Errorf("validate stored discovery winner: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate discovery winner page: %w", err)
	}
	return records, nil
}
