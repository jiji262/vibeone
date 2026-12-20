package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"cursor/internal/usage"
)

func resolveSearchOwner(ctx context.Context, tx *sql.Tx, subjectType, subjectID string) (string, string, error) {
	switch subjectType {
	case "request", "session":
		return subjectType, subjectID, nil
	case "attempt":
		var requestID string
		where, arg := attemptByID(subjectID)
		err := tx.QueryRowContext(ctx, "SELECT a.request_id FROM network_attempts a WHERE "+where, arg).Scan(&requestID)
		if err == nil {
			return "request", requestID, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", "", fmt.Errorf("resolve usage attempt search owner: %w", err)
		}
		return "attempt", subjectID, nil
	case "event":
		return storedEventSearchOwner(ctx, tx, subjectID)
	default:
		return subjectType, subjectID, nil
	}
}

func eventSearchOwner(ctx context.Context, tx *sql.Tx, item usage.Event) (string, string, error) {
	if item.RequestID != "" {
		return "request", item.RequestID, nil
	}
	if item.AttemptID != "" {
		return resolveSearchOwner(ctx, tx, "attempt", item.AttemptID)
	}
	if item.SessionID != "" {
		return "session", item.SessionID, nil
	}
	return "event", item.ID, nil
}

func storedEventSearchOwner(ctx context.Context, tx *sql.Tx, eventID string) (string, string, error) {
	var sessionID, requestID, attemptID sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT session_id,request_id,attempt_id FROM events WHERE id=?`, eventID).
		Scan(&sessionID, &requestID, &attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return "event", eventID, nil
	}
	if err != nil {
		return "", "", fmt.Errorf("resolve usage event search owner: %w", err)
	}
	return eventSearchOwner(ctx, tx, usage.Event{ID: eventID, SessionID: sessionID.String,
		RequestID: requestID.String, AttemptID: attemptID.String})
}
