package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage/collector"
)

func (repository *DiscoveryIndexRepository) HasActiveRecordGeneration(ctx context.Context,
	metadata collector.DiscoveryIndexMetadata,
) (bool, error) {
	if err := repository.ready(ctx); err != nil {
		return false, err
	}
	metadata.ModifiedAt = metadata.ModifiedAt.UTC()
	if err := collector.ValidateDiscoveryIndexMetadata(metadata); err != nil {
		return false, err
	}
	const query = `SELECT EXISTS(SELECT 1 FROM discovery_active_generations active
		JOIN discovery_record_generations generations
			ON generations.generation_id=active.generation_id
		WHERE active.source_id=? AND active.index_version=? AND active.parser_version=? AND active.path=?
			AND generations.source_id=? AND generations.index_version=? AND generations.parser_version=?
			AND generations.path=? AND generations.file_id=? AND generations.size_bytes=?
			AND generations.modified_at=? AND generations.change_token=? AND generations.state='complete')`
	var found bool
	err := repository.store.db.QueryRowContext(ctx, query,
		metadata.SourceID, metadata.IndexVersion, metadata.ParserVersion, metadata.Path,
		metadata.SourceID, metadata.IndexVersion, metadata.ParserVersion, metadata.Path,
		metadata.FileID, metadata.Size, metadata.ModifiedAt.UnixNano(), metadata.ChangeToken).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("query active discovery record generation: %w", err)
	}
	return found, nil
}

// ListActiveGenerations 一次取回整个 scope 所有完整活跃代际的元数据,
// 让预检在内存中直接判定可复用性,避免数千次逐文件 JOIN 点查。
func (repository *DiscoveryIndexRepository) ListActiveGenerations(ctx context.Context,
	scope collector.DiscoveryIndexScope,
) (map[string]collector.DiscoveryIndexMetadata, error) {
	if err := repository.ready(ctx); err != nil {
		return nil, err
	}
	if err := collector.ValidateDiscoveryIndexScope(scope); err != nil {
		return nil, err
	}
	const query = `SELECT active.path,generations.file_id,generations.size_bytes,
		generations.modified_at,generations.change_token
		FROM discovery_active_generations active
		JOIN discovery_record_generations generations
			ON generations.generation_id=active.generation_id
		WHERE active.source_id=? AND active.index_version=? AND active.parser_version=?
			AND generations.source_id=? AND generations.index_version=? AND generations.parser_version=?
			AND generations.path=active.path AND generations.state='complete'`
	rows, err := repository.store.db.QueryContext(ctx, query,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion)
	if err != nil {
		return nil, fmt.Errorf("list active discovery record generations: %w", err)
	}
	defer rows.Close()
	active := make(map[string]collector.DiscoveryIndexMetadata)
	for rows.Next() {
		meta := collector.DiscoveryIndexMetadata{
			SourceID: scope.SourceID, IndexVersion: scope.IndexVersion, ParserVersion: scope.ParserVersion,
		}
		var modifiedAt int64
		if err := rows.Scan(&meta.Path, &meta.FileID, &meta.Size, &modifiedAt, &meta.ChangeToken); err != nil {
			return nil, fmt.Errorf("scan active discovery record generation: %w", err)
		}
		meta.ModifiedAt = time.Unix(0, modifiedAt).UTC()
		active[meta.Path] = meta
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active discovery record generations: %w", err)
	}
	return active, nil
}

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

// WinnerDigests 一条 GROUP BY 算出整个 scope 全部路径的全文件聚合指纹,
// 供跳过判定整批预加载:逐文件 WinnerDigest 要对每个候选各跑一次索引扫描,
// 5800 个文件的往返和行扫加起来仍是分钟级;整批一次只过一遍索引。
func (repository *DiscoveryIndexRepository) WinnerDigests(ctx context.Context,
	scope collector.DiscoveryIndexScope,
) (map[string]string, error) {
	if err := repository.ready(ctx); err != nil {
		return nil, err
	}
	if err := collector.ValidateDiscoveryIndexScope(scope); err != nil {
		return nil, err
	}
	rows, err := repository.store.db.QueryContext(ctx, `SELECT paths.path, COUNT(*),
		COALESCE(SUM(w.line_number),0), COALESCE(SUM(w.end_offset),0), COALESCE(SUM(w.score),0)
		FROM discovery_winners w
		JOIN discovery_scopes scopes ON scopes.scope_id=w.scope_id
		JOIN discovery_scope_paths paths ON paths.path_id=w.path_id
		WHERE scopes.source_id=? AND scopes.index_version=? AND scopes.parser_version=?
		GROUP BY paths.path`,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion)
	if err != nil {
		return nil, fmt.Errorf("aggregate discovery winner fingerprints: %w", err)
	}
	defer rows.Close()
	digests := make(map[string]string)
	for rows.Next() {
		var path string
		var count, sumLine, sumOffset, sumScore int64
		if err := rows.Scan(&path, &count, &sumLine, &sumOffset, &sumScore); err != nil {
			return nil, fmt.Errorf("scan discovery winner fingerprint: %w", err)
		}
		digests[path] = fmt.Sprintf("agg1:%d-%d-%d-%d", count, sumLine, sumOffset, sumScore)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate discovery winner fingerprints: %w", err)
	}
	return digests, nil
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
