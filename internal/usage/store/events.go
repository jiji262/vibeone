package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const (
	eventJournalMaxRows   = 512 // hard replay upper bound
	eventJournalHighWater = 384 // retained after crossing the hard bound
	eventJournalMaxAge    = 24 * time.Hour
)

// AppendEventTx appends a cursor-bearing event inside the caller's transaction.
func AppendEventTx(ctx context.Context, tx *sql.Tx, name string, payload any) (int64, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("encode usage event %s: %w", name, err)
	}
	now := time.Now().UTC()
	result, err := tx.ExecContext(ctx, `INSERT INTO usage_event_journal
		(name, payload_json, created_at) VALUES (?, ?, ?)`, name, string(encoded), timestamp(now))
	if err != nil {
		return 0, fmt.Errorf("append usage event %s: %w", name, err)
	}
	cursor, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read usage event cursor: %w", err)
	}
	if err := pruneEventJournalTx(ctx, tx, now); err != nil {
		return 0, err
	}
	return cursor, nil
}
