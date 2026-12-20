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
	const query = `SELECT EXISTS(SELECT 1 FROM discovery_generations
		WHERE source_id=? AND index_version=? AND parser_version=? AND path=? AND active=1
			AND file_id=? AND size_bytes=? AND modified_at=? AND change_token=?)`
	var found bool
	err := repository.store.db.QueryRowContext(ctx, query,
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
	const query = `SELECT path,file_id,size_bytes,modified_at,change_token FROM discovery_generations
		WHERE source_id=? AND index_version=? AND parser_version=? AND active=1`
	rows, err := repository.store.db.QueryContext(ctx, query,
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

// discoveryWinnersSQL 现算全局胜者:同一范围内没有别的文件持有同键的更高分候选,
// 同分时路径靠前者胜。绝大多数键只出现在一个文件里,每行一次索引探测即可判定。
// CROSS JOIN 固定先按键找对手:交给优化器会反过来,为每一行把所有文件代际试一遍。
const discoveryWinnersSQL = ` FROM discovery_generations g JOIN discovery_records r ON r.generation=g.id
	WHERE g.source_id=? AND g.index_version=? AND g.parser_version=? AND g.active=1
		AND NOT EXISTS (SELECT 1 FROM discovery_records o CROSS JOIN discovery_generations og
			WHERE o.record_key=r.record_key AND o.generation<>r.generation AND og.id=o.generation AND og.active=1
				AND og.source_id=g.source_id AND og.index_version=g.index_version
				AND og.parser_version=g.parser_version
				AND (o.score>r.score OR (o.score=r.score AND og.path<g.path)))`

const discoveryWinnerTotalsSQL = `COUNT(*),COALESCE(SUM(r.line_number),0),
	COALESCE(SUM(r.end_offset),0),COALESCE(SUM(r.score),0)`

const (
	discoveryWinnerDigestSQL = "SELECT " + discoveryWinnerTotalsSQL + discoveryWinnersSQL +
		" AND g.path=? AND (?=0 OR r.end_offset<=?)"
	discoveryWinnerDigestsSQL = "SELECT g.path," + discoveryWinnerTotalsSQL + discoveryWinnersSQL + " GROUP BY g.id"
)

// LoadWinnerPage 按行号取一个文件的胜者;不落库的 Ordinal 恒为 0。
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
	// 聚合指纹(agg1:count-sumLine-sumOffset-sumScore),取代逐行读+SHA。旧算法每次 skip
	// 要分页读出该文件全部 winner 行再散列——大会话文件上万行,真机实测十几秒/文件。
	// 聚合在库内完成,对行增删/胜者切换/行号或偏移变化都敏感。旧 sha 格式的存量
	// checkpoint 由 collector 侧升级信任(见 claude 的 winnerStateMatches)。
	row := repository.store.db.QueryRowContext(ctx, discoveryWinnerDigestSQL, query.SourceID, query.IndexVersion,
		query.ParserVersion, query.Path, query.EndOffset, query.EndOffset)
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
	rows, err := repository.store.db.QueryContext(ctx, discoveryWinnerDigestsSQL,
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

const discoveryWinnerPageSQL = `SELECT r.record_key,r.end_offset,r.line_number,r.score` +
	discoveryWinnersSQL + ` AND g.path=? AND r.line_number>? AND (?=0 OR r.end_offset<=?)
	ORDER BY r.line_number,r.record_key LIMIT ?`

func scanDiscoveryWinnerPage(rows *sql.Rows) ([]collector.DiscoveryRecord, error) {
	defer rows.Close()
	records := make([]collector.DiscoveryRecord, 0)
	for rows.Next() {
		var record collector.DiscoveryRecord
		if err := rows.Scan(&record.Key, &record.EndOffset,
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
