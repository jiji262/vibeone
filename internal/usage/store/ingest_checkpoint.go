package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// upsertCheckpoint uses transaction commit order as the checkpoint order.
//
// The usage agent is the sole checkpoint writer: its OS leader lock owns the
// process and its ScanQueue serializes scans. Wails and other local clients use
// the agent IPC instead of writing the store. A source file may be truncated or
// rebuilt, so offsets and collector wall-clock timestamps are not globally
// monotonic and must not decide whether a committed checkpoint is retained.
func upsertCheckpoint(ctx context.Context, tx *sql.Tx, item usage.CollectorCheckpoint) error {
	const query = `INSERT INTO collector_cursors
		(collector_id, scope, source_tool, cursor, path, offset, tail_hash, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(collector_id, scope) DO UPDATE SET
		source_tool=excluded.source_tool, cursor=excluded.cursor, path=excluded.path,
		offset=excluded.offset, tail_hash=excluded.tail_hash, updated_at=excluded.updated_at`
	if _, err := tx.ExecContext(ctx, query, item.CollectorID, item.Scope, item.CollectorID,
		packText(item.Cursor), item.Path, item.Offset, item.TailHash, timestamp(item.UpdatedAt)); err != nil {
		return fmt.Errorf("upsert collector checkpoint %s: %w", item.CollectorID, err)
	}
	return nil
}
