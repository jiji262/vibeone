package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
)

// DeleteOptions injects post-commit blob GC and derived-cache rebuilding.
type DeleteOptions struct {
	GarbageCollect func(context.Context, *sql.DB) error
	Rebuild        func(context.Context) error
}

type deleteTargets struct {
	sessions  []string
	requests  []string
	attempts  []string
	events    []string
	observed  []string
	artifacts []string
	shredded  []string
}

type deleteEntitySet struct {
	kind string
	ids  []string
}

type deleteTombstoneBatch struct {
	targets deleteTargets
	at      time.Time
}

// Delete removes selected facts and tombstones them before deferred maintenance.
func (store *Store) Delete(ctx context.Context, request usage.DeleteRequest, options DeleteOptions) (usage.DeleteResult, error) {
	identities := normalizedDeleteIdentities(request.Scope.Identities)
	if len(identities) == 0 {
		return usage.DeleteResult{}, fmt.Errorf("usage delete requires identities")
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return usage.DeleteResult{}, err
	}
	result, targets, err := store.deleteLocked(ctx, identities)
	if err == nil {
		markShreddedArtifacts(targets.shredded)
	}
	usageMutationMu.Unlock()
	if err != nil {
		return usage.DeleteResult{}, err
	}
	maintenanceCtx, cancel := deleteMaintenanceContext(ctx)
	defer cancel()
	marker, pending, err := store.deleteMaintenanceMarker(maintenanceCtx)
	err = errors.Join(err, store.afterDelete(maintenanceCtx, targets, options))
	if err == nil && pending {
		err = store.recoverDeleteMaintenance(maintenanceCtx)
	}
	if err != nil {
		result.MaintenancePending = true
		result.MaintenanceAction = deleteMaintenanceAction
		markerCtx, cancelMarker := deleteMaintenanceMarkerContext(ctx)
		_ = store.recordDeleteMaintenanceGap(markerCtx, result.DeletedAt)
		cancelMarker()
		return result, nil
	}
	if pending {
		markerCtx, cancelMarker := deleteMaintenanceMarkerContext(ctx)
		clearErr := store.clearDeleteMaintenanceGapVersion(markerCtx, marker)
		stillPending, pendingErr := store.hasDeleteMaintenanceGap(markerCtx)
		if clearErr != nil || pendingErr != nil || stillPending {
			result.MaintenancePending = true
			result.MaintenanceAction = deleteMaintenanceAction
		}
		cancelMarker()
	}
	return result, nil
}

func (store *Store) deleteLocked(ctx context.Context, identities []string) (usage.DeleteResult, deleteTargets, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return usage.DeleteResult{}, deleteTargets{}, err
	}
	defer tx.Rollback()
	result, targets, err := deleteUsageTx(ctx, tx, identities)
	if err == nil {
		_, err = AppendEventTx(ctx, tx, "usage:deleted", result)
	}
	if err == nil {
		err = tx.Commit()
	}
	return result, targets, err
}

func deleteUsageTx(ctx context.Context, tx *sql.Tx, identities []string) (usage.DeleteResult, deleteTargets, error) {
	targets, err := resolveDeleteTargets(ctx, tx, identities)
	if err != nil {
		return usage.DeleteResult{}, targets, err
	}
	if err := insertTombstones(ctx, tx, deleteTombstoneBatch{targets, nowUTC()}); err != nil {
		return usage.DeleteResult{}, targets, err
	}
	if err := deleteEvidence(ctx, tx, targets); err != nil {
		return usage.DeleteResult{}, targets, err
	}
	requests, err := deleteIDs(ctx, tx, "logical_requests", targets.requests)
	if err != nil {
		return usage.DeleteResult{}, targets, err
	}
	sessions, err := deleteIDs(ctx, tx, "sessions", targets.sessions)
	if err != nil {
		return usage.DeleteResult{}, targets, err
	}
	if err := shredDeleteArtifacts(ctx, tx, targets.shredded); err != nil {
		return usage.DeleteResult{}, targets, err
	}
	if err := deleteUnreferencedArtifacts(ctx, tx, targets.artifacts); err != nil {
		return usage.DeleteResult{}, targets, err
	}
	return usage.DeleteResult{SessionsDeleted: sessions, RequestsDeleted: requests,
		DeletedAt: nowUTC()}, targets, nil
}

func resolveDeleteTargets(ctx context.Context, tx *sql.Tx, identities []string) (deleteTargets, error) {
	targets := deleteTargets{}
	for _, identity := range identities {
		kind, id := splitDeleteIdentity(identity)
		if kind == "session" || (kind == "" && rowExists(ctx, tx, "sessions", id)) {
			targets.sessions = append(targets.sessions, id)
			continue
		}
		if kind == "request" || (kind == "" && rowExists(ctx, tx, "logical_requests", id)) {
			targets.requests = append(targets.requests, id)
		}
	}
	requests, err := relatedIDs(ctx, tx, `SELECT id FROM logical_requests WHERE session_id IN (`+
		placeholders(len(targets.sessions))+`)`, targets.sessions)
	if err != nil {
		return targets, err
	}
	targets.requests = uniqueStrings(append(targets.requests, requests...))
	targets.attempts, err = relatedIDs(ctx, tx, `SELECT id FROM network_attempts WHERE request_id IN (`+
		placeholders(len(targets.requests))+`)`, targets.requests)
	if err != nil {
		return targets, err
	}
	targets.events, err = resolveDeleteEvents(ctx, tx, targets)
	if err != nil {
		return targets, err
	}
	targets.observed, err = resolveDeleteObservations(ctx, tx, targets)
	if err != nil {
		return targets, err
	}
	targets.artifacts, err = resolveDeleteArtifacts(ctx, tx, targets)
	if err == nil {
		privacy := deleteTargets{sessions: targets.sessions, requests: targets.requests}
		targets.shredded, err = resolvePrivacyArtifacts(ctx, tx, privacy)
	}
	return targets, err
}

func resolvePrivacyArtifacts(ctx context.Context, tx *sql.Tx, privacy deleteTargets) ([]string, error) {
	privacy.sessions = uniqueStrings(privacy.sessions)
	privacy.requests = uniqueStrings(privacy.requests)
	if len(privacy.sessions)+len(privacy.requests) == 0 {
		return nil, nil
	}
	var err error
	privacy.attempts, err = relatedIDs(ctx, tx, `SELECT id FROM network_attempts WHERE request_id IN (`+
		placeholders(len(privacy.requests))+`)`, privacy.requests)
	if err == nil {
		privacy.events, err = resolveDeleteEvents(ctx, tx, privacy)
	}
	if err == nil {
		privacy.observed, err = resolveDeleteObservations(ctx, tx, privacy)
	}
	if err != nil {
		return nil, err
	}
	return resolveDeleteArtifacts(ctx, tx, privacy)
}

func resolveDeleteEvents(ctx context.Context, tx *sql.Tx, targets deleteTargets) ([]string, error) {
	query := `SELECT id FROM events WHERE session_id IN (` + placeholders(len(targets.sessions)) +
		`) OR request_id IN (` + placeholders(len(targets.requests)) + `) OR attempt_id IN (` +
		placeholders(len(targets.attempts)) + `)`
	args := append(append(stringArgs(targets.sessions), stringArgs(targets.requests)...), stringArgs(targets.attempts)...)
	return relatedIDsArgs(ctx, tx, query, args)
}

func resolveDeleteObservations(ctx context.Context, tx *sql.Tx, targets deleteTargets) ([]string, error) {
	query := `SELECT id FROM observations WHERE (subject_type='session' AND subject_id IN (` +
		placeholders(len(targets.sessions)) + `)) OR (subject_type='request' AND subject_id IN (` +
		placeholders(len(targets.requests)) + `)) OR (subject_type='attempt' AND subject_id IN (` +
		placeholders(len(targets.attempts)) + `)) OR (subject_type='event' AND subject_id IN (` +
		placeholders(len(targets.events)) + `))`
	args := append(stringArgs(targets.sessions), stringArgs(targets.requests)...)
	args = append(args, stringArgs(targets.attempts)...)
	args = append(args, stringArgs(targets.events)...)
	return relatedIDsArgs(ctx, tx, query, args)
}

func resolveDeleteArtifacts(ctx context.Context, tx *sql.Tx, targets deleteTargets) ([]string, error) {
	if len(targets.events)+len(targets.observed) == 0 {
		return nil, nil
	}
	query := `SELECT artifact_id FROM events WHERE artifact_id IS NOT NULL AND id IN (` +
		placeholders(len(targets.events)) + `) UNION SELECT artifact_id FROM observations
		WHERE artifact_id IS NOT NULL AND id IN (` + placeholders(len(targets.observed)) +
		`) UNION SELECT artifact_id FROM artifact_refs WHERE (entity_type='event' AND entity_id IN (` +
		placeholders(len(targets.events)) + `)) OR (entity_type='observation' AND entity_id IN (` +
		placeholders(len(targets.observed)) + `))`
	args := append(stringArgs(targets.events), stringArgs(targets.observed)...)
	args = append(args, stringArgs(targets.events)...)
	args = append(args, stringArgs(targets.observed)...)
	return relatedIDsArgs(ctx, tx, query, args)
}

func insertTombstones(ctx context.Context, tx *sql.Tx, batch deleteTombstoneBatch) error {
	targets := batch.targets
	for _, pair := range []deleteEntitySet{{"session", targets.sessions}, {"request", targets.requests},
		{"attempt", targets.attempts}, {"event", targets.events}, {"artifact", targets.shredded}} {
		for _, id := range pair.ids {
			_, err := tx.ExecContext(ctx, `INSERT INTO tombstones(entity_type,canonical_id,deleted_at,reason)
				VALUES (?,?,?,'user_delete') ON CONFLICT(entity_type,canonical_id)
				DO UPDATE SET deleted_at=excluded.deleted_at`, pair.kind, id, timestamp(batch.at))
			if err != nil {
				return fmt.Errorf("insert usage tombstone: %w", err)
			}
		}
	}
	return nil
}

func deleteEvidence(ctx context.Context, tx *sql.Tx, targets deleteTargets) error {
	if err := deleteArtifactRefs(ctx, tx, deleteEntitySet{"event", targets.events}); err != nil {
		return err
	}
	if err := deleteArtifactRefs(ctx, tx, deleteEntitySet{"observation", targets.observed}); err != nil {
		return err
	}
	if _, err := deleteIDs(ctx, tx, "observations", targets.observed); err != nil {
		return err
	}
	for _, item := range []deleteEntitySet{{"session", targets.sessions}, {"request", targets.requests},
		{"attempt", targets.attempts},
		{"event", targets.events}, {"observation", targets.observed}} {
		if err := deleteSearchDocuments(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func deleteArtifactRefs(ctx context.Context, tx *sql.Tx, entities deleteEntitySet) error {
	if len(entities.ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM artifact_refs WHERE entity_type=? AND entity_id IN (`+
		placeholders(len(entities.ids))+`)`, append([]any{entities.kind}, stringArgs(entities.ids)...)...)
	return err
}

func deleteSearchDocuments(ctx context.Context, tx *sql.Tx, entities deleteEntitySet) error {
	if len(entities.ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM search_documents WHERE entity_type=? AND entity_id IN (`+
		placeholders(len(entities.ids))+`)`, append([]any{entities.kind}, stringArgs(entities.ids)...)...)
	return err
}
