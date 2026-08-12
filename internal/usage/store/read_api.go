package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

type JournalEvent struct {
	Cursor    int64
	Name      string
	Payload   json.RawMessage
	CreatedAt time.Time
}

func (store *Store) ListUsageEvents(ctx context.Context, after int64, limit int) ([]JournalEvent, error) {
	if after < 0 || limit < 1 || limit > 256 {
		return nil, fmt.Errorf("usage event query is invalid")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT cursor,name,payload_json,created_at
		FROM usage_event_journal WHERE cursor>? ORDER BY cursor LIMIT ?`, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list usage events: %w", err)
	}
	defer rows.Close()
	items := make([]JournalEvent, 0, limit)
	for rows.Next() {
		var item JournalEvent
		var payload string
		var created int64
		if err := rows.Scan(&item.Cursor, &item.Name, &payload, &created); err != nil {
			return nil, err
		}
		item.Payload, item.CreatedAt = json.RawMessage(payload), timeFromMicros(created)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) GetArtifactMetadata(ctx context.Context, id string) (usage.Artifact, error) {
	var item usage.Artifact
	var capture string
	var captured int64
	err := store.db.QueryRowContext(ctx, `SELECT id,source_tool,media_type,filename,size_bytes,captured_at,capture_level
		FROM artifacts WHERE id=?`, strings.TrimSpace(id)).Scan(&item.ID, &item.SourceID, &item.MediaType,
		&item.Filename, &item.SizeBytes, &captured, &capture)
	if err != nil {
		return item, fmt.Errorf("get usage artifact metadata: %w", err)
	}
	item.CapturedAt, item.CaptureLevel = timeFromMicros(captured), usage.CaptureLevel(capture)
	return item, nil
}

func (store *Store) UnknownPricingModels(ctx context.Context) ([]pricing.UnknownModel, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT provider,billing_surface,region,tier,model,COUNT(*)
		FROM network_attempts WHERE cost_covered=0 AND model<>''
		GROUP BY provider,billing_surface,region,tier,model
		ORDER BY COUNT(*) DESC,provider,billing_surface,region,tier,model`)
	if err != nil {
		return nil, fmt.Errorf("query unknown usage pricing models: %w", err)
	}
	defer rows.Close()
	items := make([]pricing.UnknownModel, 0)
	for rows.Next() {
		var item pricing.UnknownModel
		if err := rows.Scan(&item.Provider, &item.BillingSurface, &item.Region, &item.Tier,
			&item.Model, &item.Count); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

var _ sqlQueryer = (*sql.Tx)(nil)
