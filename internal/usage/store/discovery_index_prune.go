package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage/collector"
)

const discoveryKeepTable = `temp.discovery_index_keep_paths`

func pruneDiscoveryEntries(ctx context.Context, tx *sql.Tx, scope collector.DiscoveryIndexScope, paths []string) error {
	if err := prepareDiscoveryKeepTable(ctx, tx, paths); err != nil {
		return err
	}
	const query = `DELETE FROM discovery_index
		WHERE source_id=? AND index_version=? AND parser_version=?
		AND NOT EXISTS (SELECT 1 FROM temp.discovery_index_keep_paths keep WHERE keep.path=discovery_index.path)`
	if _, err := tx.ExecContext(ctx, query, scope.SourceID, scope.IndexVersion, scope.ParserVersion); err != nil {
		return fmt.Errorf("prune discovery index: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.discovery_index_keep_paths`); err != nil {
		return fmt.Errorf("clear discovery keep paths: %w", err)
	}
	return nil
}

func prepareDiscoveryKeepTable(ctx context.Context, tx *sql.Tx, paths []string) error {
	const create = `CREATE TEMP TABLE IF NOT EXISTS discovery_index_keep_paths(
		path TEXT PRIMARY KEY) WITHOUT ROWID`
	if _, err := tx.ExecContext(ctx, create); err != nil {
		return fmt.Errorf("create discovery keep paths: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.discovery_index_keep_paths`); err != nil {
		return fmt.Errorf("reset discovery keep paths: %w", err)
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO temp.discovery_index_keep_paths(path) VALUES(?)`)
	if err != nil {
		return fmt.Errorf("prepare discovery keep path: %w", err)
	}
	defer statement.Close()
	for _, path := range paths {
		if _, err := statement.ExecContext(ctx, path); err != nil {
			return fmt.Errorf("insert discovery keep path: %w", err)
		}
	}
	return nil
}
