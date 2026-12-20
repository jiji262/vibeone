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

func ingestPricedAttempts(ctx context.Context, writer *factWriter, items []usage.NetworkAttempt) error {
	realRequests := realAttemptRequests(items)
	if err := deleteReplacedInferredAttempts(ctx, writer, realRequests); err != nil {
		return err
	}
	for _, item := range items {
		if usage.IsRequestInferredAttempt(item) {
			real, err := hasRealAttempt(ctx, attemptLookup{
				tx: writer.tx, requestID: item.RequestID, pending: realRequests,
			})
			if err != nil {
				return err
			}
			if real {
				continue
			}
		}
		if err := upsertAttempt(ctx, writer, item); err != nil {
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
	ctx context.Context, writer *factWriter, requests map[string]struct{},
) error {
	for requestID := range requests {
		if err := detachInferredEvidence(ctx, writer.tx, requestID); err != nil {
			return err
		}
		if err := writer.removeAttempt(ctx, idArg(requestID), nil); err != nil {
			return fmt.Errorf("delete inferred attempt for request %s: %w", requestID, err)
		}
	}
	return nil
}

// detachInferredEvidence 把挂在推导 attempt 上的证据改挂到请求。
func detachInferredEvidence(ctx context.Context, tx *sql.Tx, requestID string) error {
	for _, statement := range []string{
		"UPDATE events SET request_id=COALESCE(request_id,?1),attempt_id=NULL WHERE attempt_id=?2",
		"UPDATE observations SET subject_type='request',subject_id=?1 WHERE subject_type='attempt' AND subject_id=?2",
		"DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=?2",
	} {
		if _, err := tx.ExecContext(ctx, statement, requestID, usage.RequestInferredAttemptID(requestID)); err != nil {
			return fmt.Errorf("detach inferred attempt evidence %s: %w", requestID, err)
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
	err := input.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM calls WHERE uid=? AND attempt_uid IS NOT NULL)",
		idArg(input.requestID)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("query real attempts for request %s: %w", input.requestID, err)
	}
	return exists, nil
}
