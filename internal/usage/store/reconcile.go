package store

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"sort"

	"cursor/internal/appdata"
)

// ReconcileReport describes recoverable file/database divergence.
type ReconcileReport struct {
	RemovedTempFiles    []string `json:"removedTempFiles,omitempty"`
	OrphanBlobIDs       []string `json:"orphanBlobIds,omitempty"`
	MissingBlobIDs      []string `json:"missingBlobIds,omitempty"`
	CorruptBlobIDs      []string `json:"corruptBlobIds,omitempty"`
	GarbageCollectedIDs []string `json:"garbageCollectedIds,omitempty"`
}

func (store *localBlobStore) Reconcile(ctx context.Context, db *sql.DB) (ReconcileReport, error) {
	if db == nil {
		return ReconcileReport{}, fmt.Errorf("usage reconcile database is nil")
	}
	if err := ctx.Err(); err != nil {
		return ReconcileReport{}, err
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return ReconcileReport{}, err
	}
	removed, err := cleanBlobTemps(ctx, store.now().UTC(), store.cache.sessionLease())
	if err != nil {
		return ReconcileReport{}, err
	}
	blobs, err := scanBlobCAS(ctx)
	if err != nil {
		return ReconcileReport{}, err
	}
	corrupt, err := store.inspect(ctx, blobs)
	if err != nil {
		return ReconcileReport{}, err
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return ReconcileReport{}, err
	}
	defer usageMutationMu.Unlock()
	if err := queueUnreferencedManifestRoots(ctx, db); err != nil {
		return ReconcileReport{}, err
	}
	garbage, err := drainPendingArtifactGarbage(ctx, db, store)
	if err != nil {
		return ReconcileReport{}, err
	}
	refCounts, err := snapshotArtifactRefs(ctx, db)
	if err != nil {
		return ReconcileReport{}, err
	}
	report := classifyBlobState(removed, corrupt, blobs, refCounts)
	report.GarbageCollectedIDs, err = collectOrphanBlobs(ctx, db, blobs, report.OrphanBlobIDs)
	report.GarbageCollectedIDs = uniqueStrings(append(garbage, report.GarbageCollectedIDs...))
	for _, id := range report.GarbageCollectedIDs {
		if cacheErr := store.cache.invalidate(id); err == nil {
			err = cacheErr
		}
	}
	return report, err
}
func inspectBlobIntegrity(ctx context.Context, blobs map[string]string) ([]string, error) {
	corrupt := make([]string, 0)
	for id, relative := range blobs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
		if os.IsNotExist(err) {
			continue
		}
		if err == nil {
			err = copyVerifiedBlob(ctx, file, io.Discard, id)
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			corrupt = append(corrupt, id)
		}
	}
	sort.Strings(corrupt)
	return corrupt, nil
}

func snapshotArtifactRefs(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin usage blob reconcile: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT blob_id,SUM(ref_count) FROM (
		SELECT a.id AS blob_id,COUNT(ar.artifact_id) AS ref_count FROM artifacts a
		LEFT JOIN artifact_refs ar ON ar.artifact_id=a.id
		WHERE NOT EXISTS(SELECT 1 FROM artifact_manifests m WHERE m.root_id=a.id) GROUP BY a.id
		UNION ALL SELECT chunk_id AS blob_id,COUNT(*) AS ref_count FROM raw_chunks GROUP BY chunk_id
	) GROUP BY blob_id`)
	if err != nil {
		return nil, fmt.Errorf("query usage artifact references: %w", err)
	}
	counts, err := scanArtifactRefCounts(rows)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit usage blob reconcile snapshot: %w", err)
	}
	return counts, nil
}

func scanArtifactRefCounts(rows *sql.Rows) (map[string]int64, error) {
	defer rows.Close()
	counts := make(map[string]int64)
	for rows.Next() {
		var id string
		var count int64
		if err := rows.Scan(&id, &count); err != nil {
			return nil, fmt.Errorf("scan usage artifact references: %w", err)
		}
		counts[id] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate usage artifact references: %w", err)
	}
	return counts, nil
}

func classifyBlobState(removed, corrupt []string, blobs map[string]string, refs map[string]int64) ReconcileReport {
	report := ReconcileReport{RemovedTempFiles: removed, CorruptBlobIDs: corrupt}
	for id := range blobs {
		if refs[id] == 0 {
			report.OrphanBlobIDs = append(report.OrphanBlobIDs, id)
		}
	}
	for id, count := range refs {
		if count > 0 {
			if _, exists := blobs[id]; !exists {
				report.MissingBlobIDs = append(report.MissingBlobIDs, id)
			}
		}
	}
	sort.Strings(report.OrphanBlobIDs)
	sort.Strings(report.MissingBlobIDs)
	return report
}

func collectOrphanBlobs(ctx context.Context, db *sql.DB, blobs map[string]string, ids []string) ([]string, error) {
	collected := make([]string, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return collected, err
		}
		if isPendingArtifact(id) {
			continue
		}
		removed, err := collectUnreferencedBlob(ctx, db, blobs[id], id)
		if err != nil {
			return collected, err
		}
		if removed {
			collected = append(collected, id)
		}
	}
	return collected, nil
}

func collectUnreferencedBlob(ctx context.Context, db *sql.DB, relative, id string) (bool, error) {
	count, err := currentArtifactRefCount(ctx, db, id)
	if err != nil || count != 0 {
		return false, err
	}
	quarantine, err := quarantineBlob(relative)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	count, err = currentArtifactRefCount(ctx, db, id)
	if err != nil || count != 0 {
		return false, restoreQuarantinedBlob(quarantine, relative, err)
	}
	if err := removeQuarantinedUsageFile(quarantine); err != nil {
		return false, restoreQuarantinedBlob(quarantine, relative, err)
	}
	count, err = currentArtifactRefCount(ctx, db, id)
	if err != nil || count != 0 {
		return false, fmt.Errorf("usage artifact reference appeared after GC for %s", id)
	}
	return true, nil
}

func quarantineBlob(relative string) (string, error) {
	file, quarantine, err := appdata.SecureCreateTemp(usageTempRelativeRoot, "gc")
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := removeUsageFile(quarantine); err != nil {
		return "", err
	}
	if err := appdata.FinalizeUsageAtomic(relative, quarantine); err != nil {
		return "", err
	}
	return quarantine, nil
}

func restoreQuarantinedBlob(quarantine, relative string, cause error) error {
	if err := appdata.FinalizeUsageAtomic(quarantine, relative); err != nil {
		return fmt.Errorf("restore referenced usage blob: %v (cause: %v)", err, cause)
	}
	return cause
}
