package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
)

// PriceProjector computes one attempt with the latest official price catalog.
// Snapshot queries never call it because their stored cost is immutable.
type PriceProjector interface {
	ProjectAttempt(context.Context, usage.NetworkAttempt) (*int64, bool, error)
}

// CurrentPriceProjector prepares one immutable price projector for a current-price query.
// The prepared projector must not retain state after that query completes.
type CurrentPriceProjector interface {
	PrepareCurrent(context.Context) (PriceProjector, error)
}

// QueryOptions supplies query-time projections without coupling store to pricing.
type QueryOptions struct {
	AggregationVersion string
	PriceProjector     PriceProjector
}

// ListSessions returns a stable, list-safe page without opening artifact CAS.
func (store *Store) ListSessions(ctx context.Context, query usage.ListSessionsQuery, projector PriceProjector) (usage.ListSessionsResult, error) {
	if err := normalizeQueryFilter(&query.Filter); err != nil {
		return usage.ListSessionsResult{}, err
	}
	limit, cursor, err := listInputs(query.Limit, query.Cursor)
	if err != nil {
		return usage.ListSessionsResult{}, err
	}
	var result usage.ListSessionsResult
	err = store.withReadSnapshot(ctx, func(tx *sql.Tx) error {
		current, prepareErr := prepareCurrentProjector(ctx, query.Filter.PricingMode, projector)
		if prepareErr != nil {
			return prepareErr
		}
		result, err = listSessionsSnapshot(ctx, tx, query.Filter, cursor, limit, current)
		return err
	})
	return result, err
}

func listInputs(limit int, encoded string) (int, pageCursor, error) {
	resolved, err := pageLimit(limit)
	if err != nil {
		return 0, pageCursor{}, err
	}
	cursor, err := decodePageCursor(encoded)
	return resolved, cursor, err
}

func listSessionsSnapshot(ctx context.Context, runner queryRunner, filter usage.DashboardFilter,
	cursor pageCursor, limit int, projector PriceProjector) (usage.ListSessionsResult, error) {
	statement, args := sessionListStatement(sessionFilter(filter), cursor, limit)
	sessions, err := querySessionPage(ctx, runner, statement, args)
	if err != nil {
		return usage.ListSessionsResult{}, err
	}
	result := sessionPage(sessions, limit)
	ids := sessionIDs(result.Items)
	requests, err := sessionRequestCounts(ctx, runner, ids)
	if err != nil {
		return result, err
	}
	attempts, err := attemptsBySession(ctx, runner, ids)
	if err != nil {
		return result, err
	}
	for index := range result.Items {
		session := result.Items[index].Session
		count := summaryCount{requests[session.ID], int64(len(attempts[session.ID]))}
		result.Items[index], err = sessionSummary(ctx, session, count,
			attempts[session.ID], filter.PricingMode, projector)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func sessionListStatement(filter queryFilter, cursor pageCursor, limit int) (string, []any) {
	statement := "SELECT " + sessionColumns + " FROM sessions s WHERE " + filter.clause
	args := append([]any(nil), filter.args...)
	if cursor.ID != "" {
		statement += " AND (s.ended_at < ? OR (s.ended_at = ? AND s.id < ?))"
		args = append(args, cursor.At, cursor.At, idArg(cursor.ID))
	}
	statement += " ORDER BY s.ended_at DESC,s.id DESC LIMIT ?"
	return statement, append(args, limit+1)
}

func querySessionPage(ctx context.Context, runner queryRunner, statement string, args []any) ([]usage.Session, error) {
	rows, err := runner.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("list usage sessions: %w", err)
	}
	defer rows.Close()
	items := make([]usage.Session, 0)
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan usage session: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func sessionPage(sessions []usage.Session, limit int) usage.ListSessionsResult {
	result := usage.ListSessionsResult{Items: make([]usage.SessionSummary, min(len(sessions), limit))}
	for index := range result.Items {
		result.Items[index].Session = sessions[index]
	}
	if len(sessions) > limit {
		last := sessions[limit-1]
		result.NextCursor = encodePageCursor(timestamp(last.EndedAt), last.ID)
	}
	return result
}

// ListRequests returns stable logical-request pages without fetching raw data.
func (store *Store) ListRequests(ctx context.Context, query usage.ListRequestsQuery, projector PriceProjector) (usage.ListRequestsResult, error) {
	query.SessionID = usage.CompactID(query.SessionID)
	if err := normalizeQueryFilter(&query.Filter); err != nil {
		return usage.ListRequestsResult{}, err
	}
	limit, cursor, err := listInputs(query.Limit, query.Cursor)
	if err != nil {
		return usage.ListRequestsResult{}, err
	}
	var result usage.ListRequestsResult
	err = store.withReadSnapshot(ctx, func(tx *sql.Tx) error {
		current, prepareErr := prepareCurrentProjector(ctx, query.Filter.PricingMode, projector)
		if prepareErr != nil {
			return prepareErr
		}
		result, err = listRequestsSnapshot(ctx, tx, query, cursor, limit, current)
		return err
	})
	return result, err
}

func listRequestsSnapshot(ctx context.Context, runner queryRunner, query usage.ListRequestsQuery,
	cursor pageCursor, limit int, projector PriceProjector) (usage.ListRequestsResult, error) {
	statement, args := requestListStatement(requestFilter(query.Filter), query.SessionID, cursor, limit)
	requests, err := queryRequestPage(ctx, runner, statement, args)
	if err != nil {
		return usage.ListRequestsResult{}, err
	}
	result := requestPage(requests, limit)
	attempts, err := attemptsByRequest(ctx, runner, requestIDs(result.Items))
	if err != nil {
		return result, err
	}
	for index := range result.Items {
		request := result.Items[index].Request
		result.Items[index], err = requestSummary(ctx, request, attempts[request.ID],
			query.Filter.PricingMode, projector)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func requestListStatement(filter queryFilter, sessionID string, cursor pageCursor, limit int) (string, []any) {
	statement := "SELECT " + requestColumns + ` FROM logical_requests r
		LEFT JOIN sessions s ON s.session_row=r.session_row WHERE ` + filter.clause
	args := append([]any(nil), filter.args...)
	if sessionID != "" {
		statement += " AND r.session_row=(SELECT n FROM session_rows WHERE uid=?)"
		args = append(args, idArg(sessionID))
	}
	if cursor.ID != "" {
		statement += " AND (r.started_at < ? OR (r.started_at = ? AND r.id < ?))"
		args = append(args, cursor.At, cursor.At, idArg(cursor.ID))
	}
	statement += " ORDER BY r.started_at DESC,r.id DESC LIMIT ?"
	return statement, append(args, limit+1)
}

func queryRequestPage(ctx context.Context, runner queryRunner, statement string, args []any) ([]usage.LogicalRequest, error) {
	rows, err := runner.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("list usage requests: %w", err)
	}
	defer rows.Close()
	items := make([]usage.LogicalRequest, 0)
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("scan usage request: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func requestPage(requests []usage.LogicalRequest, limit int) usage.ListRequestsResult {
	result := usage.ListRequestsResult{Items: make([]usage.RequestSummary, min(len(requests), limit))}
	for index := range result.Items {
		result.Items[index].Request = requests[index]
	}
	if len(requests) > limit {
		last := requests[limit-1]
		result.NextCursor = encodePageCursor(timestamp(last.StartedAt), last.ID)
	}
	return result
}

func sessionSummary(ctx context.Context, session usage.Session, count summaryCount,
	attempts []usage.NetworkAttempt, mode usage.PricingMode, projector PriceProjector) (usage.SessionSummary, error) {
	cost, coverage, err := projectedCost(ctx, attempts, mode, projector)
	if err != nil {
		return usage.SessionSummary{}, err
	}
	return usage.SessionSummary{Session: session, Requests: count.requests, Attempts: count.attempts,
		Models: append([]string(nil), session.Models...), ActiveSeconds: session.ActiveSeconds,
		EstimatedCostMicroUSD: cost, PriceCoverage: coverage}, nil
}

func requestSummary(ctx context.Context, request usage.LogicalRequest, attempts []usage.NetworkAttempt,
	mode usage.PricingMode, projector PriceProjector) (usage.RequestSummary, error) {
	cost, coverage, err := projectedCost(ctx, attempts, mode, projector)
	if err != nil {
		return usage.RequestSummary{}, err
	}
	return usage.RequestSummary{Request: request, Attempts: int64(len(attempts)),
		EstimatedCostMicroUSD: cost, PriceCoverage: coverage}, nil
}

func resolveVersion(version string) string {
	if version == "" {
		return defaultAggregationVersion
	}
	return version
}

func prepareCurrentProjector(ctx context.Context, mode usage.PricingMode,
	projector PriceProjector) (PriceProjector, error) {
	if mode != usage.PricingModeCurrent || projector == nil {
		return projector, nil
	}
	prepared, ok := projector.(CurrentPriceProjector)
	if !ok {
		return projector, nil
	}
	return prepared.PrepareCurrent(ctx)
}

func nowUTC() time.Time { return time.Now().UTC() }
