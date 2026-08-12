package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	deleteMaintenanceTimeout = 30 * time.Second
	deleteStartupTimeout     = 30 * time.Second
	deleteMarkerTimeout      = 5 * time.Second
	deleteMaintenanceGapID   = "usage-delete-maintenance"
	deleteMaintenanceSource  = "usage-maintenance"
	deleteMaintenanceReason  = "post_commit_delete_maintenance_failed"
	deleteMaintenanceAction  = "retry local usage maintenance"
	startupReconcileGapID    = "usage-startup-reconcile"
	startupReconcileReason   = "startup_reconcile_failed"
	startupReconcileAction   = "retry local usage reconciliation"
)

type maintenanceGapRecord struct {
	id, action, reason string
	at                 time.Time
}

func deleteMaintenanceContext(parent context.Context) (context.Context, context.CancelFunc) {
	return deleteBoundedContext(parent, deleteMaintenanceTimeout)
}

func deleteMaintenanceMarkerContext(parent context.Context) (context.Context, context.CancelFunc) {
	return deleteBoundedContext(parent, deleteMarkerTimeout)
}

func deleteStartupMaintenanceContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, deleteStartupTimeout)
}

func deleteBoundedContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}

func (store *Store) afterDelete(ctx context.Context, targets deleteTargets, options DeleteOptions) error {
	var gcErr error
	if options.GarbageCollect != nil {
		privacyErr := store.garbageCollectShreddedArtifacts(ctx, targets.shredded)
		gcErr = errors.Join(privacyErr, options.GarbageCollect(ctx, store.db))
	} else {
		gcErr = store.garbageCollectDeleteTargets(ctx, targets)
	}
	var rebuildErr error
	if options.Rebuild != nil {
		rebuildErr = options.Rebuild(ctx)
	} else {
		rebuildErr = store.RebuildCachedBuckets(ctx, QueryOptions{})
	}
	return errors.Join(gcErr, rebuildErr)
}

func (store *Store) recordDeleteMaintenanceGap(ctx context.Context, at time.Time) error {
	record := maintenanceGapRecord{id: deleteMaintenanceGapID, action: deleteMaintenanceAction,
		reason: deleteMaintenanceReason, at: at}
	_, err := store.recordMaintenanceGap(ctx, record)
	return err
}

func (store *Store) recordStartupReconcileGap(ctx context.Context, at time.Time) (int64, error) {
	record := maintenanceGapRecord{id: startupReconcileGapID, action: startupReconcileAction,
		reason: startupReconcileReason, at: at}
	return store.recordMaintenanceGap(ctx, record)
}

func (store *Store) recordMaintenanceGap(ctx context.Context, record maintenanceGapRecord) (int64, error) {
	const query = `INSERT INTO data_gaps
		(id,source_tool,recoverable,action,from_utc,to_utc,reason,recorded_at)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET source_tool=excluded.source_tool,
		recoverable=excluded.recoverable,action=excluded.action,from_utc=excluded.from_utc,
		to_utc=excluded.to_utc,reason=excluded.reason,
		recorded_at=MAX(excluded.recorded_at,data_gaps.recorded_at+1)`
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, query, record.id, deleteMaintenanceSource,
		1, record.action, timestamp(record.at), timestamp(record.at), record.reason, timestamp(nowUTC()))
	if err != nil {
		return 0, err
	}
	var marker int64
	if err := tx.QueryRowContext(ctx, `SELECT recorded_at FROM data_gaps WHERE id=?`, record.id).Scan(&marker); err != nil {
		return 0, err
	}
	return marker, tx.Commit()
}

func (store *Store) hasDeleteMaintenanceGap(ctx context.Context) (bool, error) {
	var exists int
	err := store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM data_gaps WHERE id=?)`, deleteMaintenanceGapID).Scan(&exists)
	return exists == 1, err
}

func (store *Store) recoverDeleteMaintenance(ctx context.Context) error {
	rebuildErr := store.RebuildCachedBuckets(ctx, QueryOptions{})
	var gcErr error
	if isProductionSQLitePath(store.path) {
		_, gcErr = NewBlobStore().Reconcile(ctx, store.db)
	}
	return errors.Join(gcErr, rebuildErr)
}

func (store *Store) clearDeleteMaintenanceGap(ctx context.Context) error {
	_, err := store.db.ExecContext(ctx, `DELETE FROM data_gaps WHERE id=?`, deleteMaintenanceGapID)
	return err
}

func (store *Store) recoverMaintenanceOnOpen(parent context.Context) {
	ctx, cancel := deleteStartupMaintenanceContext(parent)
	defer cancel()
	// The application-scoped CAS belongs to the production database. Fixture
	// databases must not use their unrelated ref-counts to collect that CAS.
	production := isProductionSQLitePath(store.path)
	var startupMarker int64
	var markerErr error
	if production {
		markerCtx, cancelMarker := deleteMaintenanceMarkerContext(parent)
		startupMarker, markerErr = store.recordStartupReconcileGap(markerCtx, nowUTC())
		cancelMarker()
	}
	deleteMarker, deletePending, _ := store.deleteMaintenanceMarker(ctx)
	var rebuildErr error
	if deletePending {
		rebuildErr = store.RebuildCachedBuckets(ctx, QueryOptions{})
	}
	var reconcileErr error
	if production {
		_, reconcileErr = store.reconcile(ctx, store.db)
	}
	if production && reconcileErr == nil && markerErr == nil {
		_ = store.clearMaintenanceGapVersion(ctx, startupReconcileGapID, startupMarker)
	}
	if deletePending && rebuildErr == nil && (!production || reconcileErr == nil) {
		_ = store.clearDeleteMaintenanceGapVersion(ctx, deleteMarker)
	}
}

func (store *Store) deleteMaintenanceMarker(ctx context.Context) (int64, bool, error) {
	var marker int64
	err := store.db.QueryRowContext(ctx, `SELECT recorded_at FROM data_gaps WHERE id=?`,
		deleteMaintenanceGapID).Scan(&marker)
	if err == nil {
		return marker, true, nil
	}
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return 0, false, err
}

func (store *Store) clearDeleteMaintenanceGapVersion(ctx context.Context, marker int64) error {
	return store.clearMaintenanceGapVersion(ctx, deleteMaintenanceGapID, marker)
}

func (store *Store) clearMaintenanceGapVersion(ctx context.Context, id string, marker int64) error {
	_, err := store.db.ExecContext(ctx, `DELETE FROM data_gaps WHERE id=? AND recorded_at=?`, id, marker)
	return err
}
