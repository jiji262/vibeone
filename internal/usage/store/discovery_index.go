package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage/collector"
)

// DiscoveryIndexRepository is the SQLite-backed discovery metadata cache.
type DiscoveryIndexRepository struct{ store *Store }

func NewDiscoveryIndexRepository(store *Store) *DiscoveryIndexRepository {
	return &DiscoveryIndexRepository{store: store}
}

func (repository *DiscoveryIndexRepository) Load(ctx context.Context, metadata collector.DiscoveryIndexMetadata) (collector.DiscoveryIndexEntry, bool, error) {
	if err := repository.ready(ctx); err != nil {
		return collector.DiscoveryIndexEntry{}, false, err
	}
	if err := collector.ValidateDiscoveryIndexMetadata(metadata); err != nil {
		return collector.DiscoveryIndexEntry{}, false, err
	}
	const query = `SELECT file_id,size_bytes,modified_at,change_token,payload,payload_checksum
		FROM discovery_index WHERE source_id=? AND index_version=? AND parser_version=? AND path=?`
	entry := collector.DiscoveryIndexEntry{Metadata: metadata}
	var modifiedAt int64
	err := repository.store.db.QueryRowContext(ctx, query, metadata.SourceID, metadata.IndexVersion,
		metadata.ParserVersion, metadata.Path).Scan(&entry.Metadata.FileID, &entry.Metadata.Size,
		&modifiedAt, &entry.Metadata.ChangeToken, &entry.Payload, &entry.PayloadChecksum)
	if errors.Is(err, sql.ErrNoRows) {
		return collector.DiscoveryIndexEntry{}, false, nil
	}
	if err != nil {
		return collector.DiscoveryIndexEntry{}, false, fmt.Errorf("load discovery index: %w", err)
	}
	entry.Metadata.ModifiedAt = time.Unix(0, modifiedAt).UTC()
	if !discoveryMetadataMatches(entry.Metadata, metadata) || collector.ValidateDiscoveryIndexEntry(entry) != nil {
		return collector.DiscoveryIndexEntry{}, false, nil
	}
	entry.Payload = append([]byte(nil), entry.Payload...)
	return entry, true, nil
}

// ListScope 一次取回整个 scope 的 discovery_index 条目,供 PrepareScanRun 冷启动跳过数千次点查。
func (repository *DiscoveryIndexRepository) ListScope(ctx context.Context,
	scope collector.DiscoveryIndexScope,
) (map[string]collector.DiscoveryIndexEntry, error) {
	if err := repository.ready(ctx); err != nil {
		return nil, err
	}
	if err := collector.ValidateDiscoveryIndexScope(scope); err != nil {
		return nil, err
	}
	const query = `SELECT path,file_id,size_bytes,modified_at,change_token,payload,payload_checksum
		FROM discovery_index WHERE source_id=? AND index_version=? AND parser_version=?`
	rows, err := repository.store.db.QueryContext(ctx, query,
		scope.SourceID, scope.IndexVersion, scope.ParserVersion)
	if err != nil {
		return nil, fmt.Errorf("list discovery index scope: %w", err)
	}
	defer rows.Close()
	entries := make(map[string]collector.DiscoveryIndexEntry)
	for rows.Next() {
		entry := collector.DiscoveryIndexEntry{Metadata: collector.DiscoveryIndexMetadata{
			SourceID: scope.SourceID, IndexVersion: scope.IndexVersion, ParserVersion: scope.ParserVersion,
		}}
		var modifiedAt int64
		if err := rows.Scan(&entry.Metadata.Path, &entry.Metadata.FileID, &entry.Metadata.Size,
			&modifiedAt, &entry.Metadata.ChangeToken, &entry.Payload, &entry.PayloadChecksum); err != nil {
			return nil, fmt.Errorf("scan discovery index scope: %w", err)
		}
		entry.Metadata.ModifiedAt = time.Unix(0, modifiedAt).UTC()
		if collector.ValidateDiscoveryIndexEntry(entry) != nil {
			continue
		}
		entry.Payload = append([]byte(nil), entry.Payload...)
		entries[entry.Metadata.Path] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate discovery index scope: %w", err)
	}
	return entries, nil
}

func (repository *DiscoveryIndexRepository) Upsert(ctx context.Context, entries []collector.DiscoveryIndexEntry) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	prepared := make([]collector.DiscoveryIndexEntry, len(entries))
	for index, entry := range entries {
		entry.PayloadChecksum = collector.DiscoveryPayloadChecksum(entry.Payload)
		if err := collector.ValidateDiscoveryIndexEntry(entry); err != nil {
			return fmt.Errorf("validate discovery index entry %d: %w", index, err)
		}
		entry.Metadata.ModifiedAt = entry.Metadata.ModifiedAt.UTC()
		entry.Payload = append([]byte(nil), entry.Payload...)
		prepared[index] = entry
	}
	return repository.mutate(ctx, func(tx *sql.Tx) error { return upsertDiscoveryEntries(ctx, tx, prepared) })
}

func (repository *DiscoveryIndexRepository) Prune(ctx context.Context, scope collector.DiscoveryIndexScope, keepPaths []string) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	if err := collector.ValidateDiscoveryIndexScope(scope); err != nil {
		return err
	}
	paths, err := validateDiscoveryPaths(keepPaths)
	if err != nil {
		return err
	}
	err = repository.mutate(ctx, func(tx *sql.Tx) error {
		return pruneDiscoveryEntries(ctx, tx, discoveryPruneInput{scope: scope, paths: paths})
	})
	if err == nil {
		repository.store.wakeDiscoveryMaintenance()
	}
	return err
}

func (repository *DiscoveryIndexRepository) Invalidate(ctx context.Context, keys []collector.DiscoveryIndexKey) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	for index, key := range keys {
		if err := collector.ValidateDiscoveryIndexKey(key); err != nil {
			return fmt.Errorf("validate discovery index key %d: %w", index, err)
		}
	}
	return repository.mutate(ctx, func(tx *sql.Tx) error {
		for _, key := range keys {
			if err := invalidateDiscoveryKey(ctx, tx, key); err != nil {
				return err
			}
		}
		return rebuildInvalidatedDiscoveryScopes(ctx, tx, keys)
	})
}

func rebuildInvalidatedDiscoveryScopes(ctx context.Context, tx *sql.Tx,
	keys []collector.DiscoveryIndexKey,
) error {
	seen := make(map[collector.DiscoveryIndexScope]struct{}, len(keys))
	for _, key := range keys {
		if _, exists := seen[key.DiscoveryIndexScope]; exists {
			continue
		}
		seen[key.DiscoveryIndexScope] = struct{}{}
		if err := rebuildDiscoveryWinners(ctx, tx, key.DiscoveryIndexScope); err != nil {
			return err
		}
	}
	return collectDiscoveryRecordGenerations(ctx, tx)
}

func (repository *DiscoveryIndexRepository) mutate(ctx context.Context, operation func(*sql.Tx) error) error {
	if err := repository.ready(ctx); err != nil {
		return err
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := repository.store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin discovery index mutation: %w", err)
	}
	if err := operation(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit discovery index mutation: %w", err)
	}
	return nil
}

func (repository *DiscoveryIndexRepository) ready(ctx context.Context) error {
	if ctx == nil {
		return errors.New("discovery index context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if repository == nil || repository.store == nil || repository.store.db == nil {
		return errors.New("usage store is closed")
	}
	return nil
}

var _ collector.DiscoveryIndexRepository = (*DiscoveryIndexRepository)(nil)
