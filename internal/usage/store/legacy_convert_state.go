package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// legacyGapRetention 之前的采集缺口只是历史诊断,不带进账本。
const legacyGapRetention = 30 * 24 * time.Hour

// legacyStateSteps 搬采集状态,并由已落好的事实重建报错的搜索文档。扫描索引、桶缓存是派生数据,
// 由下一次扫描与首次查询重建;已退役的原文游标(raw_body_cursor:*)没有读者,不搬。
func legacyStateSteps() []conversionStep {
	const dailyColumns = `id,provenance_key,source_tool,usage_date,timezone,provider_calls,turns_total,
		valid_turns_total,invalid_turns_total,` + tokenColumnList + `,total_tokens,imported_at`
	const scanColumns = `id,source_tool,producer_id,status,sequence_start,sequence_end,discovered,imported,
		deduplicated,skipped,recoverable,action,warnings_json,started_at,finished_at`
	const gapColumns = `id,source_tool,producer_id,sequence_start,sequence_end,recoverable,action,
		from_utc,to_utc,reason,recorded_at`
	const healthColumns = `id,source_tool,producer_id,status,sequence_start,sequence_end,recoverable,action,
		last_attempt_at,last_success_at,discovered,imported,deduplicated,skipped,last_error`
	const tallyColumns = `path,source_tool,model,project,terminal,bucket_start,input_tokens,cache_read_tokens,
		cache_write_tokens,output_tokens,reasoning_tokens,updated_at`
	return []conversionStep{
		{"error search documents", attemptErrorDocumentsSQL},
		{"superseded sessions", `INSERT INTO superseded_sessions(session) SELECT ` + foldedID("id") + ` FROM legacy.sessions
			WHERE source_tool='codex' AND NOT EXISTS(SELECT 1 FROM legacy.sqlite_schema WHERE name='codex_durable_usage_done')`},
		{"daily history", "INSERT INTO legacy_usage_daily(" + dailyColumns + ") SELECT " + dailyColumns +
			" FROM legacy.legacy_usage_daily"},
		{"scan runs", "INSERT INTO scan_runs(" + scanColumns + ") SELECT " + scanColumns + " FROM legacy.scan_runs"},
		{"data gaps", "INSERT INTO data_gaps(" + gapColumns + ") SELECT " + gapColumns +
			" FROM legacy.data_gaps WHERE recorded_at>=" + fmt.Sprint(timestamp(nowUTC().Add(-legacyGapRetention)))},
		{"data gap exactness", `INSERT INTO data_gap_exactness(id,exact) SELECT e.id,e.exact
			FROM legacy.data_gap_exactness e JOIN data_gaps g ON g.id=e.id`},
		{"source health", "INSERT INTO collector_health(" + healthColumns + ") SELECT " + healthColumns +
			" FROM legacy.collector_health"},
		{"tombstones", `INSERT INTO tombstones(entity_type,canonical_id,source_tool,deleted_at,reason)
			SELECT entity_type,CASE WHEN entity_type IN ('session','request','attempt')
			THEN ` + foldedID("canonical_id") + ` ELSE canonical_id END,source_tool,deleted_at,reason FROM legacy.tombstones`},
		{"settings", `INSERT INTO settings(key,value_json,revision,updated_at) SELECT key,value_json,revision,updated_at
			FROM legacy.settings WHERE substr(key,1,length('` + rawBodyCursorKeyPrefix + `'))<>'` + rawBodyCursorKeyPrefix + `'`},
		{"quick tally", "INSERT INTO quick_tally(" + tallyColumns + ") SELECT " + tallyColumns + ` FROM legacy.quick_tally
			WHERE path NOT IN (SELECT path FROM legacy.collector_cursors)`},
		{"event journal", `INSERT INTO usage_event_journal(cursor,name,payload_json,created_at)
			SELECT cursor,name,payload_json,created_at FROM legacy.usage_event_journal`},
		// 界面侧记着读到的事件序号;流水被清空过时也要从旧库的序号接着发,否则新事件会被当成旧的。
		{"event cursor", `DELETE FROM sqlite_sequence WHERE name='usage_event_journal';
			INSERT INTO sqlite_sequence(name,seq) SELECT name,seq FROM legacy.sqlite_sequence
			WHERE name='usage_event_journal'`},
	}
}

type legacyCursor struct {
	collector, scope, source, cursor, path, tailHash string
	offset, updatedAt                                int64
}

// convertLegacyCursors 逐条搬采集进度并压缩内容。日志文件已经不在的进度永远用不上,不搬。
func convertLegacyCursors(ctx context.Context, tx *sql.Tx) error {
	cursors, err := legacyCursors(ctx, tx)
	if err != nil {
		return err
	}
	const insert = `INSERT INTO collector_cursors(collector_id,scope,source_tool,cursor,path,offset,tail_hash,updated_at)
		VALUES (?,?,?,?,?,?,?,?)`
	for _, item := range cursors {
		if item.path != "" && !logFileExists(item.path) {
			continue
		}
		if _, err := tx.ExecContext(ctx, insert, item.collector, item.scope, item.source, packText(item.cursor),
			item.path, item.offset, item.tailHash, item.updatedAt); err != nil {
			return fmt.Errorf("convert collector cursor: %w", err)
		}
	}
	return nil
}

func legacyCursors(ctx context.Context, tx *sql.Tx) ([]legacyCursor, error) {
	rows, err := tx.QueryContext(ctx, `SELECT collector_id,scope,source_tool,cursor,path,offset,tail_hash,updated_at
		FROM legacy.collector_cursors`)
	if err != nil {
		return nil, fmt.Errorf("read legacy collector cursors: %w", err)
	}
	defer rows.Close()
	items := make([]legacyCursor, 0)
	for rows.Next() {
		var item legacyCursor
		if err := rows.Scan(&item.collector, &item.scope, &item.source, &item.cursor, &item.path,
			&item.offset, &item.tailHash, &item.updatedAt); err != nil {
			return nil, fmt.Errorf("scan legacy collector cursor: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// 只有确知文件不存在才算没有;没权限、磁盘未挂载等读不到的情况保留进度。
func logFileExists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
