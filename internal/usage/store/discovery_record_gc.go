package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	discoveryRecordGCRows  = 4096
	staleDiscoveryStageAge = 24 * time.Hour
)

// reclaimableDiscoveryGenerations matches generations that no active pointer can reach:
// completed generations superseded by a newer activation, and abandoned staging runs.
const reclaimableDiscoveryGenerations = `(generations.state='complete'
	AND NOT EXISTS (SELECT 1 FROM discovery_active_generations active
		WHERE active.generation_id=generations.generation_id))
	OR (generations.state='staging' AND COALESCE(generations.last_page_at,generations.created_at)<?)`

// collectDiscoveryRecordGenerations reclaims unreachable generations in one bounded pass.
// Entries are deleted first so a single pass never rewrites more than discoveryRecordGCRows.
func collectDiscoveryRecordGenerations(ctx context.Context, tx *sql.Tx) error {
	staleBefore := time.Now().UTC().Add(-staleDiscoveryStageAge).UnixMicro()
	if err := deleteReclaimableDiscoveryEntries(ctx, tx, staleBefore); err != nil {
		return err
	}
	return deleteEmptyDiscoveryGenerations(ctx, tx, staleBefore)
}

const deleteReclaimableDiscoveryEntriesSQL = `DELETE FROM discovery_record_entries
	WHERE rowid IN (SELECT entries.rowid FROM discovery_record_generations generations
		CROSS JOIN discovery_record_entries entries
			ON generations.generation_id=entries.generation_id
		WHERE ` + reclaimableDiscoveryGenerations + ` LIMIT ?)`

func deleteReclaimableDiscoveryEntries(ctx context.Context, tx *sql.Tx, staleBefore int64) error {
	if _, err := tx.ExecContext(ctx, deleteReclaimableDiscoveryEntriesSQL,
		staleBefore, discoveryRecordGCRows); err != nil {
		return fmt.Errorf("reclaim discovery record entries: %w", err)
	}
	return nil
}

const deleteEmptyDiscoveryGenerationsSQL = `DELETE FROM discovery_record_generations
	WHERE generation_id IN (SELECT generations.generation_id FROM discovery_record_generations generations
		WHERE (` + reclaimableDiscoveryGenerations + `)
			AND NOT EXISTS (SELECT 1 FROM discovery_record_entries entries
				WHERE entries.generation_id=generations.generation_id)
		LIMIT ?)`

func deleteEmptyDiscoveryGenerations(ctx context.Context, tx *sql.Tx, staleBefore int64) error {
	if _, err := tx.ExecContext(ctx, deleteEmptyDiscoveryGenerationsSQL,
		staleBefore, discoveryRecordGCRows); err != nil {
		return fmt.Errorf("reclaim discovery record generations: %w", err)
	}
	return nil
}

func migrateDiscoveryStageActivity(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('discovery_record_generations')
		WHERE name='last_page_at')`).Scan(&exists); err != nil || exists {
		return err
	}
	_, err := tx.ExecContext(ctx, "ALTER TABLE discovery_record_generations ADD COLUMN last_page_at INTEGER")
	return err
}
