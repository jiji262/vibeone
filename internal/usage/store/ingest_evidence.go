package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

func ingestArtifacts(ctx context.Context, tx *sql.Tx, items []usage.Artifact) error {
	const query = `INSERT INTO artifacts
		(id, canonical_id, content_hash, source_tool, media_type, filename, size_bytes, captured_at, capture_level)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET canonical_id=excluded.canonical_id,
		content_hash=excluded.content_hash, source_tool=excluded.source_tool, media_type=excluded.media_type,
		filename=excluded.filename, size_bytes=excluded.size_bytes, captured_at=excluded.captured_at,
		capture_level=excluded.capture_level`
	for _, item := range items {
		_, err := tx.ExecContext(ctx, query, item.ID, item.ID, item.ID, item.SourceID,
			item.MediaType, item.Filename, item.SizeBytes, timestamp(item.CapturedAt), item.CaptureLevel)
		if err != nil {
			return fmt.Errorf("upsert artifact %s: %w", item.ID, err)
		}
	}
	return nil
}

func ingestEvents(ctx context.Context, tx *sql.Tx, items []usage.Event) error {
	const query = `INSERT INTO events
		(id, canonical_id, session_id, request_id, attempt_id, sequence, event_type, occurred_at, capture_level, artifact_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET canonical_id=excluded.canonical_id, session_id=excluded.session_id,
		request_id=excluded.request_id, attempt_id=excluded.attempt_id, sequence=excluded.sequence,
		event_type=excluded.event_type, occurred_at=excluded.occurred_at,
		capture_level=excluded.capture_level, artifact_id=excluded.artifact_id`
	for _, item := range items {
		_, err := tx.ExecContext(ctx, query, item.ID, item.ID, nullableText(item.SessionID),
			nullableText(item.RequestID), nullableText(item.AttemptID), item.Sequence, item.Type,
			timestamp(item.At), item.CaptureLevel, nullableText(item.ArtifactID))
		if err != nil {
			return fmt.Errorf("upsert event %s: %w", item.ID, err)
		}
	}
	return nil
}

func ingestObservations(ctx context.Context, tx *sql.Tx, items []usage.Observation) error {
	const query = `INSERT INTO observations
		(id, provenance_key, source_tool, subject_type, subject_id, kind, observed_at, capture_level, artifact_id, rollup_excluded)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET provenance_key=excluded.provenance_key,
		source_tool=excluded.source_tool, subject_type=excluded.subject_type, subject_id=excluded.subject_id,
		kind=excluded.kind, observed_at=excluded.observed_at,
		capture_level=excluded.capture_level, artifact_id=excluded.artifact_id,
		rollup_excluded=excluded.rollup_excluded`
	for _, item := range items {
		_, err := tx.ExecContext(ctx, query, item.ID, item.ID, item.SourceID, item.SubjectType,
			item.SubjectID, item.Kind, timestamp(item.ObservedAt), item.CaptureLevel,
			nullableText(item.ArtifactID), boolInt(item.RollupExcluded))
		if err != nil {
			return fmt.Errorf("upsert observation %s: %w", item.ID, err)
		}
	}
	return nil
}

func syncArtifactRefs(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) error {
	for _, item := range batch.Events {
		if err := replaceArtifactRef(ctx, tx, "event", item.ID, item.ArtifactID); err != nil {
			return err
		}
	}
	for _, item := range batch.Observations {
		if err := replaceArtifactRef(ctx, tx, "observation", item.ID, item.ArtifactID); err != nil {
			return err
		}
	}
	for _, item := range batch.LegacyDaily {
		if err := replaceArtifactRef(ctx, tx, "legacy_daily", item.ID, item.ArtifactID); err != nil {
			return err
		}
	}
	return nil
}

func replaceArtifactRef(ctx context.Context, tx *sql.Tx, entityType, entityID, artifactID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_refs WHERE entity_type=? AND entity_id=? AND field='artifact_id'`, entityType, entityID); err != nil {
		return fmt.Errorf("delete artifact ref %s: %w", entityID, err)
	}
	if artifactID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO artifact_refs(artifact_id, entity_type, entity_id, field)
		VALUES (?, ?, ?, 'artifact_id')`, artifactID, entityType, entityID)
	if err != nil {
		return fmt.Errorf("insert artifact ref %s: %w", entityID, err)
	}
	return nil
}
