package store

import (
	"context"
	"database/sql"
	"fmt"
)

func (store *Store) rebuildSearchIndexStreamLocked(ctx context.Context, rebuild SearchIndexRebuildFunc) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin usage search rebuild: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM search_documents"); err != nil {
		return fmt.Errorf("clear usage search index: %w", err)
	}
	if err := rebuildFactSearchDocuments(ctx, tx); err != nil {
		return err
	}
	appender := &searchDocumentAppender{tx: tx}
	if err := rebuild(ctx, appender); err != nil {
		return err
	}
	if _, err := AppendEventTx(ctx, tx, "usage:index-rebuilt", map[string]int{"documents": appender.count}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit usage search rebuild: %w", err)
	}
	return nil
}

type searchDocumentAppender struct {
	tx    *sql.Tx
	count int
}

func (appender *searchDocumentAppender) Append(ctx context.Context, documents []SearchDocument) error {
	for _, document := range documents {
		if err := appendSearchDocument(ctx, appender.tx, document); err != nil {
			return err
		}
		appender.count++
	}
	return nil
}
