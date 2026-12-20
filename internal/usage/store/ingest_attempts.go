package store

import (
	"context"
	"fmt"

	"cursor/internal/usage"
)

func upsertAttempt(ctx context.Context, writer *factWriter, incoming usage.NetworkAttempt) error {
	item, stored, err := mergeStoredAttempt(ctx, writer.tx, incoming)
	if err != nil {
		return fmt.Errorf("merge network attempt %s: %w", item.ID, err)
	}
	if err := usage.ValidateTokenUsage(item.TokenUsage); err != nil {
		return fmt.Errorf("merge network attempt tokens %s: %w", item.ID, err)
	}
	row := attemptFactRow(item)
	if stored != nil && attemptFactRow(*stored).equal(row) {
		return nil
	}
	if err := writer.putAttempt(ctx, item, row, stored != nil); err != nil {
		return fmt.Errorf("upsert network attempt %s: %w", item.ID, err)
	}
	if item.Error == "" && (stored == nil || stored.Error == "") {
		return nil
	}
	return syncAttemptErrorDocument(ctx, writer.tx, item.ID)
}

// queryAttempt 按编号取一条 attempt。
func queryAttempt(ctx context.Context, runner queryRunner, id string) (usage.NetworkAttempt, error) {
	where, arg := attemptByID(id)
	return scanAttempt(runner.QueryRowContext(ctx, "SELECT "+attemptColumns+" FROM network_attempts a WHERE "+where, arg))
}
