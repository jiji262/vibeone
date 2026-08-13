package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"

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
	hash := sha256.New()
	_, _ = hash.Write([]byte("claude-winners-v2\x00"))
	for {
		page, err := repository.LoadWinnerPage(ctx, query)
		if err != nil {
			return "", err
		}
		for _, record := range page {
			writeDiscoveryWinnerDigest(hash, record)
		}
		if len(page) < query.Limit {
			break
		}
		query.AfterLine = page[len(page)-1].LineNumber
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}

// 宽键已驻留(migrations/007): scope 与 path 都经查找表换成整数, 这里改走 JOIN。
// 找不到对应的 scope/path 时 JOIN 自然为空, 语义与旧的字符串等值过滤一致。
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

type discoveryDigestWriter interface{ Write([]byte) (int, error) }

func writeDiscoveryWinnerDigest(hash discoveryDigestWriter, record collector.DiscoveryRecord) {
	for _, value := range []string{
		strconv.FormatInt(record.LineNumber, 10), record.Key, strconv.FormatInt(record.Score, 10),
	} {
		_, _ = hash.Write([]byte(value))
		_, _ = hash.Write([]byte{0})
	}
}
