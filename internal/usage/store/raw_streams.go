package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type RawStream struct {
	StreamID, ObservationID, ActiveRootID string
	ActiveGeneration                      uint64
	UpdatedAt                             time.Time
}

type RawStreamChange struct {
	Cursor                  int64
	StreamID, ObservationID string
	OldRootID, NewRootID    string
	Generation              uint64
	ChangedAt               time.Time
}

func (store *Store) ActiveRawStream(ctx context.Context, observationID string) (RawStream, bool, error) {
	var item RawStream
	var updated int64
	err := store.db.QueryRowContext(ctx, `SELECT stream_id,observation_id,active_generation,active_root_id,updated_at
		FROM raw_streams WHERE observation_id=?`, observationID).Scan(&item.StreamID, &item.ObservationID,
		&item.ActiveGeneration, &item.ActiveRootID, &updated)
	if err != nil {
		if err == sql.ErrNoRows {
			return item, false, nil
		}
		return item, false, fmt.Errorf("get usage raw stream: %w", err)
	}
	item.UpdatedAt = timeFromMicros(updated)
	return item, true, nil
}

func (store *Store) ListRawStreamChanges(ctx context.Context, after int64, limit int) ([]RawStreamChange, error) {
	if after < 0 || limit < 1 || limit > 256 {
		return nil, fmt.Errorf("usage raw stream change query is invalid")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT cursor,stream_id,observation_id,old_root_id,new_root_id,generation,changed_at
		FROM raw_stream_changes WHERE cursor>? ORDER BY cursor LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]RawStreamChange, 0, limit)
	for rows.Next() {
		var item RawStreamChange
		var changed int64
		if err := rows.Scan(&item.Cursor, &item.StreamID, &item.ObservationID, &item.OldRootID,
			&item.NewRootID, &item.Generation, &changed); err != nil {
			return nil, err
		}
		item.ChangedAt = timeFromMicros(changed)
		items = append(items, item)
	}
	return items, rows.Err()
}
