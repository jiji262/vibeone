package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// shredDeleteArtifacts applies the privacy-first transitional policy for
// collector JSONL: shared evidence and all of its derived search projections
// are removed globally. Artifact deletion cascades refs and detaches facts.
func shredDeleteArtifacts(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if err := deleteDerivedArtifactSearchDocuments(ctx, tx, ids); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM artifacts WHERE id IN (`+placeholders(len(ids))+`)`, stringArgs(ids)...)
	if err != nil {
		return fmt.Errorf("shred usage delete artifacts: %w", err)
	}
	return nil
}

func deleteDerivedArtifactSearchDocuments(ctx context.Context, tx *sql.Tx, ids []string) error {
	queries := []string{
		`DELETE FROM search_documents WHERE entity_type='artifact' AND entity_id IN (` + placeholders(len(ids)) + `)`,
		`DELETE FROM search_documents WHERE EXISTS (SELECT 1 FROM observations o
			WHERE o.artifact_id IN (` + placeholders(len(ids)) + `)
			AND ((search_documents.entity_type='observation' AND search_documents.entity_id=o.id) OR
			(o.subject_type=search_documents.entity_type AND o.subject_id=search_documents.entity_id)))`,
		`DELETE FROM search_documents WHERE EXISTS (SELECT 1 FROM events e
			WHERE e.artifact_id IN (` + placeholders(len(ids)) + `) AND
			((search_documents.entity_type='event' AND search_documents.entity_id=e.id) OR
			(search_documents.entity_type='session' AND search_documents.entity_id=e.session_id) OR
			(search_documents.entity_type='request' AND search_documents.entity_id=e.request_id) OR
			(search_documents.entity_type='attempt' AND search_documents.entity_id=e.attempt_id)))`,
	}
	for _, query := range queries {
		if _, err := tx.ExecContext(ctx, query, stringArgs(ids)...); err != nil {
			return fmt.Errorf("delete usage artifact search projections: %w", err)
		}
	}
	return nil
}

func deleteUnreferencedArtifacts(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM artifacts WHERE id IN (`+placeholders(len(ids))+
		`) AND NOT EXISTS(SELECT 1 FROM artifact_refs WHERE artifact_id=artifacts.id)`, stringArgs(ids)...)
	return err
}

func (store *Store) garbageCollectDeleteTargets(ctx context.Context, targets deleteTargets) error {
	privacyErr := store.garbageCollectShreddedArtifacts(ctx, targets.shredded)
	regular := excludeArtifactIDs(targets.artifacts, targets.shredded)
	return errors.Join(privacyErr, store.garbageCollectArtifactIDs(ctx, regular))
}

func (store *Store) garbageCollectShreddedArtifacts(ctx context.Context, ids []string) error {
	blobs, ok := store.publisher.(*localBlobStore)
	if !ok {
		blobs = NewBlobStore().(*localBlobStore)
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	var result error
	for _, id := range uniqueStrings(ids) {
		result = errors.Join(result, store.garbageCollectShreddedArtifact(ctx, blobs, id))
	}
	_, drainErr := store.drainArtifactGarbage(ctx)
	return errors.Join(result, drainErr)
}

func (store *Store) garbageCollectShreddedArtifact(ctx context.Context, blobs *localBlobStore, id string) error {
	var tombstoned bool
	err := store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tombstones
		WHERE entity_type='artifact' AND canonical_id=?)`, id).Scan(&tombstoned)
	if err != nil || !tombstoned {
		return errors.Join(err, fmt.Errorf("usage artifact privacy tombstone missing for %s", id))
	}
	relative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return err
	}
	exists, err := secureBlobExists(relative)
	if err == nil && exists {
		var removed bool
		removed, err = collectUnreferencedBlob(ctx, store.db, relative, id)
		if err == nil && !removed {
			err = fmt.Errorf("shredded usage artifact remains referenced: %s", id)
		}
	}
	if err != nil {
		return err
	}
	return blobs.cache.invalidate(id)
}

func excludeArtifactIDs(all, excluded []string) []string {
	blocked := make(map[string]struct{}, len(excluded))
	for _, id := range excluded {
		blocked[id] = struct{}{}
	}
	kept := make([]string, 0, len(all))
	for _, id := range uniqueStrings(all) {
		if _, exists := blocked[id]; !exists {
			kept = append(kept, id)
		}
	}
	return kept
}
