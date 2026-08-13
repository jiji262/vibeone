package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

// RecordScanProgress appends one intermediate usage:scan-progress event in a
// short standalone transaction. It deliberately skips usageMutationMu: progress
// is advisory, the payload is tiny, and queueing behind an in-flight ingest
// batch would defeat its purpose. SQLite's busy timeout serialises the write.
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
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit scan progress: %w", err)
	}
	return nil
}
