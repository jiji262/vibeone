package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

type sessionEvidence struct {
	events       []usage.Event
	artifacts    []usage.Artifact
	observations []usage.Observation
	children     []string
}

func (evidence sessionEvidence) detail(summary usage.SessionSummary,
	requests []usage.RequestSummary) usage.SessionDetail {
	return usage.SessionDetail{Summary: summary, Requests: requests, Events: evidence.events,
		Artifacts: evidence.artifacts, Observations: evidence.observations,
		ChildSessionIDs: evidence.children, GeneratedAt: nowUTC()}
}

func loadSessionEvidence(ctx context.Context, runner queryRunner, id string) (sessionEvidence, error) {
	var result sessionEvidence
	var err error
	if result.events, err = eventsFor(ctx, runner, "session_id", id); err != nil {
		return result, err
	}
	if result.observations, err = observationsForSession(ctx, runner, id); err != nil {
		return result, err
	}
	if result.artifacts, err = artifactsForSession(ctx, runner, id); err != nil {
		return result, err
	}
	result.children, err = childSessionIDs(ctx, runner, id)
	return result, err
}

type requestEvidence struct {
	events       []usage.Event
	artifacts    []usage.Artifact
	observations []usage.Observation
}

func (evidence requestEvidence) detail(summary usage.RequestSummary,
	attempts []usage.NetworkAttempt) usage.RequestDetail {
	return usage.RequestDetail{Summary: summary, Attempts: attempts, Events: evidence.events,
		Artifacts: evidence.artifacts, Observations: evidence.observations, GeneratedAt: nowUTC()}
}

func loadRequestEvidence(ctx context.Context, runner queryRunner, id string) (requestEvidence, error) {
	var result requestEvidence
	var err error
	if result.events, err = eventsFor(ctx, runner, "request_id", id); err != nil {
		return result, err
	}
	if result.observations, err = observationsForRequest(ctx, runner, id); err != nil {
		return result, err
	}
	result.artifacts, err = artifactsForRequest(ctx, runner, id)
	return result, err
}

func eventsFor(ctx context.Context, runner queryRunner, column, id string) ([]usage.Event, error) {
	if column != "session_id" && column != "request_id" && column != "attempt_id" {
		return nil, fmt.Errorf("invalid event relationship")
	}
	query := `SELECT id,COALESCE(session_id,''),COALESCE(request_id,''),COALESCE(attempt_id,''),
		sequence,event_type,occurred_at,capture_level,COALESCE(artifact_id,'')
		FROM events WHERE ` + column + `=? ORDER BY occurred_at,sequence,id`
	rows, err := runner.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query usage events: %w", err)
	}
	defer rows.Close()
	items := make([]usage.Event, 0)
	for rows.Next() {
		var item usage.Event
		var at int64
		var capture string
		if err := rows.Scan(&item.ID, &item.SessionID, &item.RequestID, &item.AttemptID,
			&item.Sequence, &item.Type, &at, &capture, &item.ArtifactID); err != nil {
			return nil, fmt.Errorf("scan usage event: %w", err)
		}
		item.At, item.CaptureLevel = timeFromMicros(at), usage.CaptureLevel(capture)
		items = append(items, item)
	}
	return items, rows.Err()
}

func observationsForRequest(ctx context.Context, runner queryRunner, id string) ([]usage.Observation, error) {
	query := `SELECT o.id,o.source_tool,o.subject_type,o.subject_id,o.kind,o.observed_at,
		o.capture_level,COALESCE(o.artifact_id,''),o.rollup_excluded FROM observations o
		WHERE (o.subject_type='request' AND o.subject_id=?) OR
		(o.subject_type='attempt' AND o.subject_id IN (SELECT id FROM network_attempts WHERE request_id=?))
		ORDER BY o.observed_at,o.id`
	rows, err := runner.QueryContext(ctx, query, id, id)
	if err != nil {
		return nil, fmt.Errorf("query request observations: %w", err)
	}
	defer rows.Close()
	return scanObservations(rows)
}

func observationsForSession(ctx context.Context, runner queryRunner, id string) ([]usage.Observation, error) {
	query := `SELECT o.id,o.source_tool,o.subject_type,o.subject_id,o.kind,o.observed_at,
		o.capture_level,COALESCE(o.artifact_id,''),o.rollup_excluded FROM observations o
		WHERE (o.subject_type='session' AND o.subject_id=?) OR
		(o.subject_type='request' AND o.subject_id IN (SELECT r.id FROM ` + sessionToRequests + ` WHERE owner.uid=?))
		ORDER BY o.observed_at,o.id`
	rows, err := runner.QueryContext(ctx, query, id, id)
	if err != nil {
		return nil, fmt.Errorf("query session observations: %w", err)
	}
	defer rows.Close()
	return scanObservations(rows)
}

func scanObservations(rows *sql.Rows) ([]usage.Observation, error) {
	items := make([]usage.Observation, 0)
	for rows.Next() {
		var item usage.Observation
		var at int64
		var capture string
		var excluded int
		if err := rows.Scan(&item.ID, &item.SourceID, &item.SubjectType, &item.SubjectID,
			&item.Kind, &at, &capture, &item.ArtifactID, &excluded); err != nil {
			return nil, fmt.Errorf("scan usage observation: %w", err)
		}
		item.ObservedAt, item.CaptureLevel = timeFromMicros(at), usage.CaptureLevel(capture)
		item.RollupExcluded = excluded != 0
		items = append(items, item)
	}
	return items, rows.Err()
}

func childSessionIDs(ctx context.Context, runner queryRunner, id string) ([]string, error) {
	rows, err := runner.QueryContext(ctx, `SELECT child_id FROM session_edges
		WHERE parent_id=? AND relation='parent' ORDER BY child_id`, id)
	if err != nil {
		return nil, fmt.Errorf("query child sessions: %w", err)
	}
	defer rows.Close()
	items := make([]string, 0)
	for rows.Next() {
		var child string
		if err := rows.Scan(&child); err != nil {
			return nil, err
		}
		items = append(items, child)
	}
	return items, rows.Err()
}
