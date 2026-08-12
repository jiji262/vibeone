package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// UsageEventBounds returns the retained replay window. A zero range is empty.
func (store *Store) UsageEventBounds(ctx context.Context) (int64, int64, error) {
	if store == nil || store.db == nil {
		return 0, 0, fmt.Errorf("usage store is closed")
	}
	var oldest, newest sql.NullInt64
	if err := store.db.QueryRowContext(ctx, `SELECT MIN(cursor), MAX(cursor) FROM usage_event_journal`).Scan(&oldest, &newest); err != nil {
		return 0, 0, fmt.Errorf("read usage event bounds: %w", err)
	}
	if !oldest.Valid || !newest.Valid {
		return 0, 0, nil
	}
	return oldest.Int64, newest.Int64, nil
}

func pruneEventJournalTx(ctx context.Context, tx *sql.Tx, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_event_journal WHERE created_at < ?`, timestamp(now.Add(-eventJournalMaxAge))); err != nil {
		return fmt.Errorf("expire usage events: %w", err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_event_journal`).Scan(&count); err != nil {
		return fmt.Errorf("count usage events: %w", err)
	}
	if count <= eventJournalMaxRows {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_event_journal WHERE cursor < (
		SELECT cursor FROM usage_event_journal ORDER BY cursor DESC LIMIT 1 OFFSET ?
	)`, eventJournalHighWater-1); err != nil {
		return fmt.Errorf("prune usage events: %w", err)
	}
	return nil
}
