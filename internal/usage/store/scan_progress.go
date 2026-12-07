package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// RecordScanProgress appends one intermediate usage:scan-progress event in a
// short standalone transaction. It deliberately skips usageMutationMu: progress
// is advisory, the payload is tiny, and queueing behind an in-flight ingest
// batch would defeat its purpose.
//
// 这条路径能安全地绕开 usageMutationMu,唯一的依据是 DSN 里的 _txlock=immediate:
// 写事务开事务即取写锁,冲突退化成 busy_timeout 等待。此前这里写的是"busy timeout
// 会序列化写入"——那是错的:延迟事务升级为写时冲突,SQLite 返回 SQLITE_BUSY_SNAPSHOT
// (517),busy_timeout 对 517 完全无效。本函数因此曾在 ingest 的读写之间提交并让整轮
// 扫描 state=failed 停在 1405/7440。新增不持锁的写入者前,先确认 immediate 仍然成立。
func (store *Store) RecordScanProgress(ctx context.Context, report usage.CollectReport) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin scan progress: %w", err)
	}
	defer tx.Rollback()
	if _, err := AppendEventTx(ctx, tx, "usage:scan-progress", collectorEventPayload(report)); err != nil {
		return err
	}
	// 快照与事件同事务:页面打开时经 healthFrom 恢复横幅,不必等下一条节流事件。
	if err := upsertScanProgressSnapshot(ctx, tx, report); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit scan progress: %w", err)
	}
	return nil
}

func upsertScanProgressSnapshot(ctx context.Context, tx *sql.Tx, report usage.CollectReport) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_progress
		(source_tool,discovered,completed_candidates,imported,pending_work,phase,prepared_candidates,updated_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(source_tool) DO UPDATE SET discovered=excluded.discovered,
		completed_candidates=excluded.completed_candidates, imported=excluded.imported,
		pending_work=excluded.pending_work, phase=excluded.phase,
		prepared_candidates=excluded.prepared_candidates, updated_at=excluded.updated_at`,
		report.SourceID, report.Discovered, report.CompletedCandidates, report.Imported,
		boolInt(report.PendingWork), report.Phase, report.PreparedCandidates, timestamp(nowUTC())); err != nil {
		return fmt.Errorf("record scan progress snapshot: %w", err)
	}
	return nil
}

// clearScanProgressSnapshot 在终态落库时清掉进行中快照:无论本轮是正常扫完、
// 暂停取消还是出错中止,都不应把旧进度留在 health.scanProgress 里继续亮 10 分钟。
func clearScanProgressSnapshot(ctx context.Context, tx *sql.Tx, sourceID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM scan_progress WHERE source_tool=?`, sourceID); err != nil {
		return fmt.Errorf("clear scan progress snapshot: %w", err)
	}
	return nil
}
