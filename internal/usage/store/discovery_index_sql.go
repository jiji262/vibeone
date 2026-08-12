package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"cursor/internal/usage/collector"
)

const discoveryUpsertSQL = `INSERT INTO discovery_index(
	source_id,index_version,parser_version,path,file_id,size_bytes,modified_at,change_token,
	payload,payload_checksum,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(source_id,index_version,parser_version,path) DO UPDATE SET
	file_id=excluded.file_id,size_bytes=excluded.size_bytes,modified_at=excluded.modified_at,
	change_token=excluded.change_token,payload=excluded.payload,
	payload_checksum=excluded.payload_checksum,updated_at=excluded.updated_at`

func upsertDiscoveryEntries(ctx context.Context, tx *sql.Tx, entries []collector.DiscoveryIndexEntry) error {
	statement, err := tx.PrepareContext(ctx, discoveryUpsertSQL)
	if err != nil {
		return fmt.Errorf("prepare discovery index upsert: %w", err)
	}
	defer statement.Close()
	for _, entry := range entries {
		metadata := entry.Metadata
		_, err := statement.ExecContext(ctx, metadata.SourceID, metadata.IndexVersion,
			metadata.ParserVersion, metadata.Path, metadata.FileID, metadata.Size,
			metadata.ModifiedAt.UnixNano(), metadata.ChangeToken, entry.Payload,
			entry.PayloadChecksum, time.Now().UTC().UnixMicro())
		if err != nil {
			return fmt.Errorf("upsert discovery index: %w", err)
		}
	}
	return nil
}

func invalidateDiscoveryKey(ctx context.Context, tx *sql.Tx, key collector.DiscoveryIndexKey) error {
	const compact = `DELETE FROM discovery_index
		WHERE source_id=? AND index_version=? AND parser_version=? AND path=?`
	_, err := tx.ExecContext(ctx, compact, key.SourceID, key.IndexVersion, key.ParserVersion, key.Path)
	if err != nil {
		return fmt.Errorf("invalidate discovery index: %w", err)
	}
	const active = `DELETE FROM discovery_active_generations
		WHERE source_id=? AND index_version=? AND parser_version=? AND path=?`
	_, err = tx.ExecContext(ctx, active, key.SourceID, key.IndexVersion, key.ParserVersion, key.Path)
	if err != nil {
		return fmt.Errorf("invalidate active discovery generation: %w", err)
	}
	return nil
}

func validateDiscoveryPaths(paths []string) ([]string, error) {
	seen := make(map[string]struct{}, len(paths))
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			return nil, fmt.Errorf("discovery index keep path is empty")
		}
		if _, exists := seen[path]; exists {
			continue
		}
		seen[path] = struct{}{}
		result = append(result, path)
	}
	return result, nil
}

func discoveryMetadataMatches(stored, requested collector.DiscoveryIndexMetadata) bool {
	return stored.SourceID == requested.SourceID && stored.IndexVersion == requested.IndexVersion &&
		stored.ParserVersion == requested.ParserVersion && stored.Path == requested.Path &&
		stored.FileID == requested.FileID && stored.Size == requested.Size &&
		stored.ModifiedAt.Equal(requested.ModifiedAt.UTC()) && stored.ChangeToken == requested.ChangeToken
}
