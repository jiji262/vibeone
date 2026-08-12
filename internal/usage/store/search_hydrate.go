package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

var indexedEntityTypes = map[string]bool{
	"session": true, "request": true, "attempt": true,
	"event": true, "artifact": true, "observation": true,
}

func hydrateSearchDocument(ctx context.Context, tx *sql.Tx, document *SearchDocument) error {
	var err error
	switch document.EntityType {
	case "session":
		err = hydrateSessionDocument(ctx, tx, document)
	case "request":
		err = hydrateRequestDocument(ctx, tx, document)
	case "attempt":
		err = hydrateAttemptDocument(ctx, tx, document)
	case "event":
		err = hydrateEventDocument(ctx, tx, document)
	case "artifact":
		err = hydrateArtifactDocument(ctx, tx, document)
	case "observation":
		err = hydrateObservationDocument(ctx, tx, document)
	}
	if err != nil {
		return fmt.Errorf("resolve usage search entity %s: %w", document.EntityID, err)
	}
	if len(document.ProvenanceSources) == 0 {
		document.ProvenanceSources = []string{document.SourceID}
	}
	document.OccurredAt = document.OccurredAt.UTC()
	return nil
}

func hydrateSessionDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture string
	err := tx.QueryRowContext(ctx, `SELECT source_tool,primary_model,project,device_id,
		terminal_id,capture_level,started_at FROM sessions WHERE id=?`, item.EntityID).
		Scan(&item.SourceID, &item.Model, &item.Project, &item.DeviceID, &item.TerminalID, &capture, &occurred)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	if err == nil {
		item.ProvenanceSources, err = queryDocumentProvenance(ctx, tx, sessionDocumentProvenanceSQL,
			[]any{item.EntityID, item.EntityID, item.EntityID})
	}
	return err
}

func hydrateRequestDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture string
	err := tx.QueryRowContext(ctx, `SELECT r.source_tool,r.model,COALESCE(s.project,''),
		r.device_id,r.terminal_id,r.capture_level,r.started_at FROM logical_requests r
		LEFT JOIN sessions s ON s.id=r.session_id WHERE r.id=?`, item.EntityID).
		Scan(&item.SourceID, &item.Model, &item.Project, &item.DeviceID, &item.TerminalID, &capture, &occurred)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	if err == nil {
		item.ProvenanceSources, err = queryDocumentProvenance(ctx, tx, requestDocumentProvenanceSQL,
			[]any{item.EntityID, item.EntityID})
	}
	return err
}

func hydrateAttemptDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture string
	err := tx.QueryRowContext(ctx, `SELECT a.source_tool,a.model,COALESCE(s.project,''),
		a.device_id,a.terminal_id,a.capture_level,a.started_at FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id LEFT JOIN sessions s ON s.id=r.session_id
		WHERE a.id=?`, item.EntityID).
		Scan(&item.SourceID, &item.Model, &item.Project, &item.DeviceID, &item.TerminalID, &capture, &occurred)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	if err == nil {
		item.ProvenanceSources, err = queryDocumentProvenance(ctx, tx, `SELECT source_tool,kind FROM observations
			WHERE subject_type='attempt' AND subject_id=?`, []any{item.EntityID})
	}
	return err
}

func hydrateEventDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(a.source_tool,r.source_tool,s.source_tool,''),
		COALESCE(a.model,r.model,s.primary_model,''),COALESCE(s.project,''),COALESCE(a.device_id,r.device_id,s.device_id,''),
		COALESCE(a.terminal_id,r.terminal_id,s.terminal_id,''),e.capture_level,e.occurred_at FROM events e
		LEFT JOIN network_attempts a ON a.id=e.attempt_id
		LEFT JOIN logical_requests r ON r.id=COALESCE(e.request_id,a.request_id)
		LEFT JOIN sessions s ON s.id=COALESCE(e.session_id,r.session_id) WHERE e.id=?`, item.EntityID).
		Scan(&item.SourceID, &item.Model, &item.Project, &item.DeviceID, &item.TerminalID, &capture, &occurred)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	return err
}

func hydrateArtifactDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture string
	err := tx.QueryRowContext(ctx, `SELECT source_tool,capture_level,captured_at
		FROM artifacts WHERE id=?`, item.EntityID).Scan(&item.SourceID, &capture, &occurred)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	return err
}

func hydrateObservationDocument(ctx context.Context, tx *sql.Tx, item *SearchDocument) error {
	var occurred int64
	var capture, subjectType, subjectID, kind string
	err := tx.QueryRowContext(ctx, `SELECT source_tool,capture_level,observed_at,subject_type,subject_id,kind
		FROM observations WHERE id=?`, item.EntityID).Scan(&item.SourceID, &capture, &occurred, &subjectType, &subjectID, &kind)
	item.CaptureLevel, item.OccurredAt = usage.CaptureLevel(capture), timeFromMicros(occurred)
	item.ProvenanceSources = appendProvenance(item.ProvenanceSources, item.SourceID, kind)
	if err == nil {
		err = hydrateSubjectDimensions(ctx, tx, item, subjectType, subjectID)
	}
	return err
}

const requestDocumentProvenanceSQL = `SELECT source_tool,kind FROM observations WHERE
	(subject_type='request' AND subject_id=?) OR (subject_type='attempt' AND subject_id IN
	(SELECT id FROM network_attempts WHERE request_id=?))`

const sessionDocumentProvenanceSQL = `SELECT source_tool,kind FROM observations WHERE
	(subject_type='session' AND subject_id=?) OR (subject_type='request' AND subject_id IN
	(SELECT id FROM logical_requests WHERE session_id=?)) OR (subject_type='attempt' AND subject_id IN
	(SELECT a.id FROM network_attempts a JOIN logical_requests r ON r.id=a.request_id WHERE r.session_id=?))`

func queryDocumentProvenance(ctx context.Context, tx *sql.Tx, query string, args []any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]string, 0)
	for rows.Next() {
		var source, kind string
		if err := rows.Scan(&source, &kind); err != nil {
			return nil, err
		}
		items = appendProvenance(items, source, kind)
	}
	return items, rows.Err()
}

func hydrateSubjectDimensions(ctx context.Context, tx *sql.Tx, item *SearchDocument, subjectType, subjectID string) error {
	copy := *item
	copy.EntityID = subjectID
	switch subjectType {
	case "session":
		return hydrateSubjectSession(ctx, tx, item, &copy)
	case "request":
		return hydrateSubjectRequest(ctx, tx, item, &copy)
	case "attempt":
		return hydrateSubjectAttempt(ctx, tx, item, &copy)
	default:
		return nil
	}
}

func hydrateSubjectSession(ctx context.Context, tx *sql.Tx, target, source *SearchDocument) error {
	if err := hydrateSessionDocument(ctx, tx, source); err != nil {
		return err
	}
	copySearchDimensions(target, source)
	return nil
}

func hydrateSubjectRequest(ctx context.Context, tx *sql.Tx, target, source *SearchDocument) error {
	if err := hydrateRequestDocument(ctx, tx, source); err != nil {
		return err
	}
	copySearchDimensions(target, source)
	return nil
}

func hydrateSubjectAttempt(ctx context.Context, tx *sql.Tx, target, source *SearchDocument) error {
	if err := hydrateAttemptDocument(ctx, tx, source); err != nil {
		return err
	}
	copySearchDimensions(target, source)
	return nil
}

func copySearchDimensions(target, source *SearchDocument) {
	target.Model, target.Project = source.Model, source.Project
	target.DeviceID, target.TerminalID = source.DeviceID, source.TerminalID
}
