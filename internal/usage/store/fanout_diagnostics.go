package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

// RecordDiagnosticGap persists one already-sanitized runtime gap.
func (store *Store) RecordDiagnosticGap(ctx context.Context, gap usage.DataGap) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	if ctx == nil {
		return fmt.Errorf("diagnostic gap context is required")
	}
	if gap.ID == "" || gap.SourceID == "" {
		return fmt.Errorf("diagnostic gap identity is required")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin diagnostic gap: %w", err)
	}
	defer tx.Rollback()
	if err := recordGap(ctx, tx, gap); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit diagnostic gap: %w", err)
	}
	return nil
}
