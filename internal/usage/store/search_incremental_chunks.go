package store

import (
	"context"
	"database/sql"
	"fmt"
)

// replaceRawChunkSearchOriginsTx follows the active manifest in the same
// transaction that advances its stream. Each chunk is already owner-aligned.
func replaceRawChunkSearchOriginsTx(ctx context.Context, tx *sql.Tx, oldRootID, newRootID string) error {
	if oldRootID != "" && oldRootID != newRootID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM search_index_origins
			WHERE source_kind='raw_chunk' AND source_id=?`, oldRootID); err != nil {
			return fmt.Errorf("delete retired raw chunk search origins: %w", err)
		}
	}
	if newRootID == "" || newRootID == oldRootID {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.ordinal,c.start_offset,c.byte_length,c.owner_type,c.owner_id,
		COALESCE(a.media_type,'application/x-ndjson') FROM raw_chunks c
		LEFT JOIN artifacts a ON a.id=c.root_id WHERE c.root_id=? ORDER BY c.ordinal`, newRootID)
	if err != nil {
		return fmt.Errorf("list active raw chunk search origins: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ordinal, start, length int64
		var ownerType, ownerID, mediaType string
		if err := rows.Scan(&ordinal, &start, &length, &ownerType, &ownerID, &mediaType); err != nil {
			return fmt.Errorf("scan active raw chunk search origin: %w", err)
		}
		if ownerType != "request" && ownerType != "session" {
			return fmt.Errorf("raw chunk search owner %q is invalid", ownerType)
		}
		item := searchIndexOrigin{ID: searchOriginID("raw_chunk", newRootID, ordinal),
			SourceKind: "raw_chunk", SourceID: newRootID, SourceOrdinal: ordinal,
			ArtifactID: newRootID, MediaType: mediaType, StartOffset: start,
			EndOffset: start + length, EntityType: ownerType, EntityID: ownerID}
		if err := upsertSearchIndexOriginTx(ctx, tx, item); err != nil {
			return err
		}
	}
	return rows.Err()
}
