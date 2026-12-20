package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

func ingestSessions(ctx context.Context, writer *factWriter, items []usage.Session) error {
	for _, item := range items {
		if err := upsertSession(ctx, writer, item); err != nil {
			return err
		}
	}
	return nil
}

func upsertSession(ctx context.Context, writer *factWriter, incoming usage.Session) error {
	item, stored, err := mergeStoredSession(ctx, writer.tx, incoming)
	if err != nil {
		return fmt.Errorf("merge session %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge session tokens %s: %w", item.ID, err)
	}
	row, err := sessionFactRow(item)
	if err != nil {
		return err
	}
	if stored != nil {
		if existing, err := sessionFactRow(*stored); err != nil || existing.equal(row) {
			return err
		}
	}
	if err := writer.putSession(ctx, item, row); err != nil {
		return fmt.Errorf("upsert session %s: %w", item.ID, err)
	}
	return nil
}
