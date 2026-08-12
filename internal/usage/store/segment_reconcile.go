package store

import (
	"context"
	"database/sql"
)

func queueUnreferencedManifestRoots(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO artifact_gc_pending(root_id,queued_at)
		SELECT m.root_id,? FROM artifact_manifests m
		WHERE NOT EXISTS(SELECT 1 FROM artifact_refs ar WHERE ar.artifact_id=m.root_id)
		AND NOT EXISTS(SELECT 1 FROM raw_streams rs WHERE rs.active_root_id=m.root_id)`, timestamp(nowUTC()))
	return err
}
