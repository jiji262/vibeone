package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

const artifactColumns = `a.id,a.source_tool,a.media_type,a.filename,a.size_bytes,a.captured_at,a.capture_level`

func artifactsForRequest(ctx context.Context, runner queryRunner, requestID string) ([]usage.Artifact, error) {
	query := "SELECT DISTINCT " + artifactColumns + ` FROM artifacts a
		JOIN artifact_refs ar ON ar.artifact_id=a.id
		WHERE (ar.entity_type='event' AND ar.entity_id IN
		 (SELECT id FROM events WHERE request_id=?))
		OR (ar.entity_type='observation' AND ar.entity_id IN
		 (SELECT id FROM observations WHERE (subject_type='request' AND subject_id=?) OR
		 (subject_type='attempt' AND subject_id IN (SELECT id FROM network_attempts WHERE request_id=?))))
		ORDER BY a.captured_at,a.id`
	rows, err := runner.QueryContext(ctx, query, requestID, requestID, requestID)
	if err != nil {
		return nil, fmt.Errorf("query request artifacts: %w", err)
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

func artifactsForSession(ctx context.Context, runner queryRunner, sessionID string) ([]usage.Artifact, error) {
	query := "SELECT DISTINCT " + artifactColumns + ` FROM artifacts a
		JOIN artifact_refs ar ON ar.artifact_id=a.id
		WHERE (ar.entity_type='event' AND ar.entity_id IN
		 (SELECT id FROM events WHERE session_id=?))
		OR (ar.entity_type='observation' AND ar.entity_id IN
		 (SELECT id FROM observations WHERE (subject_type='session' AND subject_id=?) OR
		 (subject_type='request' AND subject_id IN (SELECT r.id FROM ` + sessionToRequests + ` WHERE owner.uid=?))))
		ORDER BY a.captured_at,a.id`
	rows, err := runner.QueryContext(ctx, query, sessionID, sessionID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query session artifacts: %w", err)
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

func scanArtifacts(rows *sql.Rows) ([]usage.Artifact, error) {
	items := make([]usage.Artifact, 0)
	for rows.Next() {
		var item usage.Artifact
		var captured int64
		var capture string
		if err := rows.Scan(&item.ID, &item.SourceID, &item.MediaType, &item.Filename,
			&item.SizeBytes, &captured, &capture); err != nil {
			return nil, fmt.Errorf("scan usage artifact: %w", err)
		}
		item.CapturedAt, item.CaptureLevel = timeFromMicros(captured), usage.CaptureLevel(capture)
		items = append(items, item)
	}
	return items, rows.Err()
}
