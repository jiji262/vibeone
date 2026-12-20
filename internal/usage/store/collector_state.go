package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
)

// LoadCheckpoint returns one collector/scope cursor when present.
func (store *Store) LoadCheckpoint(ctx context.Context, collectorID, scope string) (usage.CollectorCheckpoint, bool, error) {
	if store == nil || store.db == nil {
		return usage.CollectorCheckpoint{}, false, fmt.Errorf("usage store is closed")
	}
	item, err := scanCheckpoint(store.db.QueryRowContext(ctx,
		"SELECT "+checkpointColumns+" FROM collector_cursors WHERE collector_id=? AND scope=?", collectorID, scope))
	if errors.Is(err, sql.ErrNoRows) {
		return usage.CollectorCheckpoint{}, false, nil
	}
	if err != nil {
		return usage.CollectorCheckpoint{}, false, fmt.Errorf("load collector checkpoint: %w", err)
	}
	return item, true, nil
}

const checkpointColumns = "collector_id,scope,cursor,path,offset,tail_hash,updated_at"

func scanCheckpoint(row rowScanner) (usage.CollectorCheckpoint, error) {
	var item usage.CollectorCheckpoint
	var cursor []byte
	var updatedAt int64
	err := row.Scan(&item.CollectorID, &item.Scope, &cursor, &item.Path, &item.Offset, &item.TailHash, &updatedAt)
	if err == nil {
		item.Cursor, err = unpackText(cursor)
	}
	item.UpdatedAt = time.UnixMicro(updatedAt).UTC()
	return item, err
}

// IsTombstoned reports whether a canonical identity was explicitly deleted.
// 会话、请求的墓碑存折过的编号,证据的墓碑存原编号,两种都查。
func (store *Store) IsTombstoned(ctx context.Context, identity string) (bool, error) {
	if store == nil || store.db == nil {
		return false, fmt.Errorf("usage store is closed")
	}
	var exists int
	err := store.db.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM tombstones WHERE canonical_id IN (?,?))", identity, usage.CompactID(identity)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("query usage tombstone: %w", err)
	}
	return exists == 1, nil
}

// RecordCollectorOutcome atomically persists a scan, latest health, and its gaps.
// ListCheckpoints 整批取回该 collector 的全部 checkpoint,按 scope 建索引。
// 逐文件 LoadCheckpoint 点查在 5800 个候选的跳过循环里是主要往返成本,
// run 开始一次装入内存后每候选只剩 map 查找。
func (store *Store) ListCheckpoints(ctx context.Context, collectorID string) (map[string]usage.CollectorCheckpoint, error) {
	rows, err := store.db.QueryContext(ctx,
		"SELECT "+checkpointColumns+" FROM collector_cursors WHERE collector_id=?", collectorID)
	if err != nil {
		return nil, fmt.Errorf("list collector checkpoints: %w", err)
	}
	defer rows.Close()
	checkpoints := make(map[string]usage.CollectorCheckpoint)
	for rows.Next() {
		item, err := scanCheckpoint(rows)
		if err != nil {
			return nil, fmt.Errorf("scan collector checkpoint: %w", err)
		}
		checkpoints[item.Scope] = item
	}
	return checkpoints, rows.Err()
}

// ListTombstones 整批取回全部墓碑 canonical_id。墓碑只在用户删除数据时写入,量级很小。
func (store *Store) ListTombstones(ctx context.Context) (map[string]struct{}, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT canonical_id FROM tombstones`)
	if err != nil {
		return nil, fmt.Errorf("list usage tombstones: %w", err)
	}
	defer rows.Close()
	identities := make(map[string]struct{})
	for rows.Next() {
		var identity string
		if err := rows.Scan(&identity); err != nil {
			return nil, fmt.Errorf("scan usage tombstone: %w", err)
		}
		identities[identity] = struct{}{}
	}
	return identities, rows.Err()
}

// ListCheckpointScopes 一次取回该 collector 全部已有 checkpoint 的 scope,
// 供扫描排序把可续跑的候选排到最前。
func (store *Store) ListCheckpointScopes(ctx context.Context, collectorID string) (map[string]struct{}, error) {
	rows, err := store.db.QueryContext(ctx,
		`SELECT scope FROM collector_cursors WHERE collector_id=?`, collectorID)
	if err != nil {
		return nil, fmt.Errorf("list usage checkpoint scopes: %w", err)
	}
	defer rows.Close()
	scopes := make(map[string]struct{})
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		scopes[scope] = struct{}{}
	}
	return scopes, rows.Err()
}

func (store *Store) RecordCollectorOutcome(ctx context.Context, report usage.CollectReport, health usage.SourceHealth, gaps []usage.DataGap) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin collector outcome: %w", err)
	}
	defer tx.Rollback()
	if err := recordScan(ctx, tx, report); err != nil {
		return err
	}
	if err := recordSourceHealth(ctx, tx, health); err != nil {
		return err
	}
	for _, gap := range gaps {
		if err := recordGap(ctx, tx, gap); err != nil {
			return err
		}
	}
	// 终态与事件同事务清掉进行中快照:无论扫完、暂停还是失败,health 都不会再
	// 投影上一轮残留的未完成进度。
	if err := clearScanProgressSnapshot(ctx, tx, report.SourceID); err != nil {
		return err
	}
	if _, err := AppendEventTx(ctx, tx, "usage:scan-progress", collectorEventPayload(report)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit collector outcome: %w", err)
	}
	return nil
}

func collectorEventPayload(report usage.CollectReport) map[string]any {
	payload := map[string]any{
		"sourceId": report.SourceID, "status": report.Status,
		"discovered": report.Discovered, "completedCandidates": report.CompletedCandidates,
		"imported":     report.Imported,
		"deduplicated": report.Deduplicated, "skipped": report.Skipped,
	}
	if report.PreparedCandidates > 0 {
		payload["preparedCandidates"] = report.PreparedCandidates
	}
	if report.PendingWork {
		payload["pendingWork"] = true
	}
	if report.Phase != "" {
		payload["phase"] = report.Phase
	}
	return payload
}

func recordScan(ctx context.Context, tx *sql.Tx, report usage.CollectReport) error {
	warnings, err := json.Marshal(report.Warnings)
	if err != nil {
		return fmt.Errorf("encode scan warnings: %w", err)
	}
	const query = `INSERT INTO scan_runs
		(id, source_tool, producer_id, status, sequence_start, sequence_end, discovered, imported,
		 deduplicated, skipped, recoverable, action, warnings_json, started_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET source_tool=excluded.source_tool, producer_id=excluded.producer_id,
		status=excluded.status, sequence_start=excluded.sequence_start, sequence_end=excluded.sequence_end,
		discovered=excluded.discovered, imported=excluded.imported, deduplicated=excluded.deduplicated,
		skipped=excluded.skipped, recoverable=excluded.recoverable, action=excluded.action,
		warnings_json=excluded.warnings_json, started_at=excluded.started_at, finished_at=excluded.finished_at`
	_, err = tx.ExecContext(ctx, query, report.ID, report.SourceID, report.ProducerID, report.Status,
		report.SequenceStart, report.SequenceEnd, report.Discovered, report.Imported, report.Deduplicated,
		report.Skipped, boolInt(report.Recoverable), report.Action, string(warnings),
		timestamp(report.StartedAt), timestamp(report.FinishedAt))
	if err != nil {
		return fmt.Errorf("record usage scan %s: %w", report.ID, err)
	}
	return nil
}

func recordSourceHealth(ctx context.Context, tx *sql.Tx, health usage.SourceHealth) error {
	const query = `INSERT INTO collector_health
		(id, source_tool, producer_id, status, sequence_start, sequence_end, recoverable, action,
		 last_attempt_at, last_success_at, discovered, imported, deduplicated, skipped, last_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_tool) DO UPDATE SET id=excluded.id, producer_id=excluded.producer_id,
		status=excluded.status, sequence_start=excluded.sequence_start, sequence_end=excluded.sequence_end,
		recoverable=excluded.recoverable, action=excluded.action, last_attempt_at=excluded.last_attempt_at,
		last_success_at=COALESCE(excluded.last_success_at, collector_health.last_success_at),
		discovered=excluded.discovered, imported=excluded.imported,
		deduplicated=excluded.deduplicated, skipped=excluded.skipped, last_error=excluded.last_error`
	_, err := tx.ExecContext(ctx, query, health.ID, health.SourceID, health.ProducerID, health.Status,
		health.SequenceStart, health.SequenceEnd, boolInt(health.Recoverable), health.Action,
		timestamp(health.LastAttemptAt), nullableTimestamp(health.LastSuccessAt), health.Discovered,
		health.Imported, health.Deduplicated, health.Skipped, health.LastError)
	if err != nil {
		return fmt.Errorf("record source health %s: %w", health.SourceID, err)
	}
	return nil
}

func recordGap(ctx context.Context, tx *sql.Tx, gap usage.DataGap) error {
	const query = `INSERT INTO data_gaps
		(id, source_tool, producer_id, sequence_start, sequence_end, recoverable, action,
		 from_utc, to_utc, reason, recorded_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET source_tool=excluded.source_tool, producer_id=excluded.producer_id,
		sequence_start=excluded.sequence_start, sequence_end=excluded.sequence_end,
		recoverable=excluded.recoverable, action=excluded.action, from_utc=excluded.from_utc,
		to_utc=excluded.to_utc, reason=excluded.reason, recorded_at=excluded.recorded_at`
	_, err := tx.ExecContext(ctx, query, gap.ID, gap.SourceID, gap.ProducerID,
		gap.SequenceStart, gap.SequenceEnd, boolInt(gap.Recoverable), gap.Action,
		timestamp(gap.From), timestamp(gap.To), gap.Reason, timestamp(gap.RecordedAt))
	if err != nil {
		return fmt.Errorf("record data gap %s: %w", gap.ID, err)
	}
	return recordGapExact(ctx, tx, gap)
}

func recordGapExact(ctx context.Context, tx *sql.Tx, gap usage.DataGap) error {
	const query = `INSERT INTO data_gap_exactness(id, exact) VALUES (?, ?)
		ON CONFLICT(id) DO UPDATE SET exact=excluded.exact`
	if _, err := tx.ExecContext(ctx, query, gap.ID, boolInt(gap.Exact)); err != nil {
		return fmt.Errorf("record data gap exactness %s: %w", gap.ID, err)
	}
	return nil
}
