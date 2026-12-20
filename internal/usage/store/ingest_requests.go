package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

func ingestRequests(ctx context.Context, writer *factWriter, items []usage.LogicalRequest) error {
	for _, item := range items {
		if err := upsertRequest(ctx, writer, item); err != nil {
			return err
		}
	}
	return nil
}

func upsertRequest(ctx context.Context, writer *factWriter, incoming usage.LogicalRequest) error {
	item, stored, err := mergeStoredRequest(ctx, writer.tx, incoming)
	if err != nil {
		return fmt.Errorf("merge logical request %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge logical request tokens %s: %w", item.ID, err)
	}
	row := requestFactRow(item)
	if stored != nil && requestFactRow(*stored).equal(row) {
		return nil
	}
	if err := writer.putRequest(ctx, item, row, stored); err != nil {
		return fmt.Errorf("upsert logical request %s: %w", item.ID, err)
	}
	return nil
}
