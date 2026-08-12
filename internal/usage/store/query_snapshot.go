package store

import (
	"context"
	"database/sql"
	"fmt"
)

type queryRunner interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (store *Store) withReadSnapshot(ctx context.Context, read func(*sql.Tx) error) error {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin usage read snapshot: %w", err)
	}
	defer tx.Rollback()
	if err := read(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage read snapshot: %w", err)
	}
	return nil
}
