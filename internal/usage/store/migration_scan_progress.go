package store

import (
	"context"
	"database/sql"
	"fmt"
)

type scanProgressColumn struct {
	name       string
	definition string
}

var scanProgressExtraColumns = []scanProgressColumn{
	{name: "imported", definition: "INTEGER NOT NULL DEFAULT 0"},
	{name: "pending_work", definition: "INTEGER NOT NULL DEFAULT 0"},
	{name: "phase", definition: "TEXT NOT NULL DEFAULT ''"},
	{name: "prepared_candidates", definition: "INTEGER NOT NULL DEFAULT 0"},
}

// migrateScanProgressDetails 幂等补齐 scan_progress 的进度明细列(O(1) 元数据改动)。
func migrateScanProgressDetails(ctx context.Context, tx *sql.Tx) error {
	for _, column := range scanProgressExtraColumns {
		var present bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('scan_progress')
			WHERE name=?)`, column.name).Scan(&present); err != nil {
			return fmt.Errorf("inspect scan_progress.%s: %w", column.name, err)
		}
		if present {
			continue
		}
		statement := fmt.Sprintf("ALTER TABLE scan_progress ADD COLUMN %s %s", column.name, column.definition)
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate scan_progress.%s: %w", column.name, err)
		}
	}
	return nil
}
