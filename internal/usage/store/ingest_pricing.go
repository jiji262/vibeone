package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

const pricingSnapshotUpsert = `INSERT INTO pricing_snapshots
	(id, version, effective_at, catalog_json, source_url, created_at)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO NOTHING`

func ingestPricingSnapshots(ctx context.Context, tx *sql.Tx, items []usage.PricingSnapshot) error {
	for _, item := range items {
		_, err := tx.ExecContext(ctx, pricingSnapshotUpsert, item.ID, item.Version,
			timestamp(item.EffectiveAt), item.CatalogJSON, item.SourceURL, timestamp(item.CreatedAt))
		if err != nil {
			return fmt.Errorf("upsert pricing snapshot %s: %w", item.ID, err)
		}
	}
	return nil
}

func ingestPricedAttempts(ctx context.Context, tx *sql.Tx, items []usage.NetworkAttempt) error {
	realRequests := realAttemptRequests(items)
	if err := deleteReplacedInferredAttempts(ctx, tx, realRequests); err != nil {
		return err
	}
	for _, item := range items {
		if usage.IsRequestInferredAttempt(item) {
			real, err := hasRealAttempt(ctx, attemptLookup{
				tx: tx, requestID: item.RequestID, pending: realRequests,
			})
			if err != nil {
				return err
			}
			if real {
				continue
			}
		}
		if err := upsertAttempt(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func realAttemptRequests(items []usage.NetworkAttempt) map[string]struct{} {
	result := make(map[string]struct{})
	for _, item := range items {
		if item.RequestID != "" && !usage.IsRequestInferredAttempt(item) {
			result[item.RequestID] = struct{}{}
		}
	}
	return result
}

func deleteReplacedInferredAttempts(
	ctx context.Context, tx *sql.Tx, requests map[string]struct{},
) error {
	for requestID := range requests {
		inferredID := usage.RequestInferredAttemptID(requestID)
		if err := detachInferredEvidence(ctx, tx, requestID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM network_attempts WHERE id=? AND request_id=?", inferredID, requestID); err != nil {
			return fmt.Errorf("delete inferred attempt for request %s: %w", requestID, err)
		}
	}
	return nil
}

func detachInferredEvidence(ctx context.Context, tx *sql.Tx, requestID string) error {
	inferredID := usage.RequestInferredAttemptID(requestID)
	statements := []struct {
		query string
		args  []any
	}{
		{`UPDATE events SET request_id=COALESCE(request_id,?),attempt_id=NULL WHERE attempt_id=?`,
			[]any{requestID, inferredID}},
		{`UPDATE observations SET subject_type='request',subject_id=?
			WHERE subject_type='attempt' AND subject_id=?`, []any{requestID, inferredID}},
		{`DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=?`, []any{inferredID}},
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return fmt.Errorf("detach inferred attempt evidence %s: %w", inferredID, err)
		}
	}
	return nil
}

type attemptLookup struct {
	tx        *sql.Tx
	requestID string
	pending   map[string]struct{}
}

func hasRealAttempt(ctx context.Context, input attemptLookup) (bool, error) {
	if _, found := input.pending[input.requestID]; found {
		return true, nil
	}
	var exists bool
	err := input.tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM network_attempts
		WHERE request_id=? AND id<>?)`, input.requestID,
		usage.RequestInferredAttemptID(input.requestID)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("query real attempts for request %s: %w", input.requestID, err)
	}
	return exists, nil
}
