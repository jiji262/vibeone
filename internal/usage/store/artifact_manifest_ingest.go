package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
)

func (store *Store) publishArtifactManifestContents(
	ctx context.Context, manifests []usage.ArtifactManifest,
) ([]usage.Artifact, error) {
	seen := make(map[string]struct{})
	published := make([]usage.Artifact, 0)
	for _, manifest := range manifests {
		for _, segment := range manifest.Segments {
			if segment.Content == nil {
				continue
			}
			if _, duplicate := seen[segment.ID]; duplicate {
				continue
			}
			result, err := store.publishArtifact(ctx, segment.Content)
			if err != nil {
				return published, fmt.Errorf("publish usage chunk %s: %w", segment.ID, err)
			}
			published = append(published, result)
			if result.ID != segment.ID || result.SizeBytes != segment.ByteLength {
				return published, fmt.Errorf("published usage chunk %s identity or size mismatch", segment.ID)
			}
			seen[segment.ID] = struct{}{}
		}
	}
	return published, nil
}

func ingestArtifactManifests(ctx context.Context, tx *sql.Tx, items []usage.ArtifactManifest) error {
	for _, item := range items {
		exists, err := artifactManifestExists(ctx, tx, item.RootID)
		if err != nil {
			return err
		}
		if !exists {
			if err := insertArtifactManifest(ctx, tx, item); err != nil {
				return err
			}
		} else if err := verifyStoredManifest(ctx, tx, item); err != nil {
			return err
		}
		if err := activateRawStream(ctx, tx, item); err != nil {
			return err
		}
	}
	return nil
}

func artifactManifestExists(ctx context.Context, tx *sql.Tx, rootID string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM artifact_manifests WHERE root_id=?)`, rootID).Scan(&exists)
	return exists, err
}

func insertArtifactManifest(ctx context.Context, tx *sql.Tx, item usage.ArtifactManifest) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO artifact_manifests
		(root_id,stream_id,generation,observation_id,previous_root_id,total_bytes,format_version,created_at)
		VALUES (?,?,?,?,?,?,?,?)`, item.RootID, item.StreamID, item.Generation, item.ObservationID,
		item.PreviousRootID, item.TotalBytes, usage.ArtifactManifestVersion, timestamp(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("insert usage artifact manifest %s: %w", item.RootID, err)
	}
	for ordinal, segment := range item.Segments {
		confidence := normalizedConfidence(segment.OwnerConfidence)
		_, err := tx.ExecContext(ctx, `INSERT INTO raw_chunks
			(root_id,ordinal,chunk_id,start_offset,byte_length,source_start,first_line,line_count,
			 owner_type,owner_id,owner_confidence) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			item.RootID, ordinal, segment.ID, segment.StartOffset, segment.ByteLength, segment.SourceStart,
			segment.FirstLine, segment.LineCount, segment.OwnerType, segment.OwnerID, confidence)
		if err != nil {
			return fmt.Errorf("insert usage raw chunk %s/%d: %w", item.RootID, ordinal, err)
		}
	}
	return verifyReusedPrefix(ctx, tx, item)
}

func verifyReusedPrefix(ctx context.Context, tx *sql.Tx, item usage.ArtifactManifest) error {
	for ordinal := 0; ordinal < item.ReusePrefix; ordinal++ {
		segment := item.Segments[ordinal]
		var id, ownerType, ownerID string
		var start, length, sourceStart, firstLine, lineCount int64
		err := tx.QueryRowContext(ctx, `SELECT chunk_id,start_offset,byte_length,source_start,first_line,line_count,
			owner_type,owner_id FROM raw_chunks WHERE root_id=? AND ordinal=?`, item.PreviousRootID, ordinal).
			Scan(&id, &start, &length, &sourceStart, &firstLine, &lineCount, &ownerType, &ownerID)
		if err != nil || id != segment.ID || start != segment.StartOffset || length != segment.ByteLength ||
			sourceStart != segment.SourceStart || firstLine != segment.FirstLine || lineCount != segment.LineCount ||
			ownerType != segment.OwnerType || ownerID != segment.OwnerID {
			return fmt.Errorf("artifact manifest reused prefix %d does not match previous root", ordinal)
		}
	}
	return nil
}

func verifyStoredManifest(ctx context.Context, tx *sql.Tx, item usage.ArtifactManifest) error {
	var streamID, observationID, previousRoot string
	var generation uint64
	var total int64
	err := tx.QueryRowContext(ctx, `SELECT stream_id,generation,observation_id,previous_root_id,total_bytes
		FROM artifact_manifests WHERE root_id=?`, item.RootID).
		Scan(&streamID, &generation, &observationID, &previousRoot, &total)
	if err != nil || streamID != item.StreamID || generation != item.Generation || observationID != item.ObservationID ||
		previousRoot != item.PreviousRootID || total != item.TotalBytes {
		return fmt.Errorf("stored usage artifact manifest %s conflicts with ingest", item.RootID)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM raw_chunks WHERE root_id=?`, item.RootID).Scan(&count); err != nil {
		return err
	}
	if count != len(item.Segments) {
		return fmt.Errorf("stored usage artifact manifest %s has different chunks", item.RootID)
	}
	return nil
}

func activateRawStream(ctx context.Context, tx *sql.Tx, item usage.ArtifactManifest) error {
	var oldRoot, observationID string
	var oldGeneration uint64
	err := tx.QueryRowContext(ctx, `SELECT active_root_id,active_generation,observation_id
		FROM raw_streams WHERE stream_id=?`, item.StreamID).Scan(&oldRoot, &oldGeneration, &observationID)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil {
		if observationID != item.ObservationID || (oldRoot != item.RootID && item.PreviousRootID != oldRoot) ||
			item.Generation < oldGeneration || (item.Generation > oldGeneration && item.ReusePrefix > 0) {
			return fmt.Errorf("usage raw stream %s activation is stale", item.StreamID)
		}
	}
	if oldRoot == item.RootID {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO raw_streams
		(stream_id,observation_id,active_generation,active_root_id,updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(stream_id) DO UPDATE SET active_generation=excluded.active_generation,
		active_root_id=excluded.active_root_id,updated_at=excluded.updated_at`, item.StreamID,
		item.ObservationID, item.Generation, item.RootID, timestamp(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("activate usage raw stream %s: %w", item.StreamID, err)
	}
	if oldRoot != "" {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO artifact_gc_pending(root_id,queued_at) VALUES (?,?)`,
			oldRoot, timestamp(time.Now().UTC())); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO raw_stream_changes
		(stream_id,observation_id,old_root_id,new_root_id,generation,changed_at) VALUES (?,?,?,?,?,?)`,
		item.StreamID, item.ObservationID, oldRoot, item.RootID, item.Generation, timestamp(time.Now().UTC()))
	if err != nil {
		return err
	}
	return replaceRawChunkSearchOriginsTx(ctx, tx, oldRoot, item.RootID)
}

func filterArtifactManifests(batch usage.IngestBatch) []usage.ArtifactManifest {
	roots := artifactIDSet(batch.Artifacts)
	kept := make([]usage.ArtifactManifest, 0, len(batch.ArtifactManifests))
	for _, item := range batch.ArtifactManifests {
		if _, exists := roots[item.RootID]; exists {
			kept = append(kept, item)
		}
	}
	return kept
}

func pendingManifestSegments(items []usage.ArtifactManifest) []usage.Artifact {
	seen := make(map[string]struct{})
	pending := make([]usage.Artifact, 0)
	for _, manifest := range items {
		for ordinal, segment := range manifest.Segments {
			if ordinal < manifest.ReusePrefix {
				continue
			}
			if _, exists := seen[segment.ID]; segment.Content == nil && !exists {
				pending = append(pending, usage.Artifact{ID: segment.ID})
				seen[segment.ID] = struct{}{}
			}
		}
	}
	return pending
}
