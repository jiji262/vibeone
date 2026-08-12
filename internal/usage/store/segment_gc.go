package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
)

const artifactGCPageSize = 128

func (store *Store) drainArtifactGarbage(ctx context.Context) ([]string, error) {
	blobs, ok := store.publisher.(*localBlobStore)
	if !ok {
		blobs = NewBlobStore().(*localBlobStore)
	}
	return drainPendingArtifactGarbage(ctx, store.db, blobs)
}

func drainPendingArtifactGarbage(
	ctx context.Context, db *sql.DB, blobs *localBlobStore,
) ([]string, error) {
	for {
		processed, err := retirePendingRoots(ctx, db)
		if err != nil {
			return nil, err
		}
		if processed < artifactGCPageSize {
			break
		}
	}
	return collectPendingSegments(ctx, db, blobs)
}

func retirePendingRoots(ctx context.Context, db *sql.DB) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT root_id FROM artifact_gc_pending ORDER BY queued_at,root_id LIMIT ?`, artifactGCPageSize)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, artifactGCPageSize)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := retirePendingRoot(ctx, tx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit()
}

func retirePendingRoot(ctx context.Context, tx *sql.Tx, rootID string) error {
	var live bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM artifact_refs WHERE artifact_id=?) OR
		EXISTS(SELECT 1 FROM raw_streams WHERE active_root_id=?)`, rootID, rootID).Scan(&live)
	if err != nil {
		return err
	}
	if live {
		_, err = tx.ExecContext(ctx, `DELETE FROM artifact_gc_pending WHERE root_id=?`, rootID)
		return err
	}
	chunks, manifest, err := rootPhysicalChunks(ctx, tx, rootID)
	if err != nil {
		return err
	}
	if !manifest {
		chunks = append(chunks, rootID)
	}
	for _, id := range uniqueStrings(chunks) {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO segment_gc_pending(chunk_id,queued_at)
			VALUES (?,?)`, id, timestamp(nowUTC())); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifacts WHERE id=? AND
		NOT EXISTS(SELECT 1 FROM artifact_refs WHERE artifact_id=artifacts.id) AND
		NOT EXISTS(SELECT 1 FROM raw_streams WHERE active_root_id=artifacts.id)`, rootID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM artifact_gc_pending WHERE root_id=?`, rootID)
	return err
}

func rootPhysicalChunks(ctx context.Context, tx *sql.Tx, rootID string) ([]string, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT chunk_id FROM raw_chunks WHERE root_id=? ORDER BY ordinal`, rootID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	chunks := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, false, err
		}
		chunks = append(chunks, id)
	}
	var manifest bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM artifact_manifests WHERE root_id=?)`, rootID).Scan(&manifest)
	return chunks, manifest, errors.Join(rows.Err(), err)
}

func collectPendingSegments(ctx context.Context, db *sql.DB, blobs *localBlobStore) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT chunk_id FROM segment_gc_pending ORDER BY queued_at,chunk_id`)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	collected := make([]string, 0, len(ids))
	for _, id := range ids {
		removed, err := collectPendingSegment(ctx, db, blobs, id)
		if err != nil {
			return collected, err
		}
		if removed {
			collected = append(collected, id)
		}
	}
	return collected, nil
}

func collectPendingSegment(ctx context.Context, db *sql.DB, blobs *localBlobStore, id string) (bool, error) {
	count, err := currentArtifactRefCount(ctx, db, id)
	if err != nil || count != 0 || isPendingArtifact(id) {
		return false, err
	}
	relative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return false, err
	}
	exists, err := secureBlobExists(relative)
	removed := false
	if err == nil && exists {
		removed, err = collectUnreferencedBlob(ctx, db, relative, id)
	}
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if count, err = currentArtifactRefCount(ctx, db, id); err != nil || count != 0 {
		return false, err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM segment_gc_pending WHERE chunk_id=?`, id); err != nil {
		return false, fmt.Errorf("clear pending usage chunk GC: %w", err)
	}
	return removed, blobs.cache.invalidate(id)
}
