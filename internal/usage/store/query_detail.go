package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

// GetSession loads session drill-down facts without reading artifact bytes.
func (store *Store) GetSession(ctx context.Context, id string, projector PriceProjector) (usage.SessionDetail, error) {
	id = usage.CompactID(id)
	var result usage.SessionDetail
	var readErr error
	err := store.withReadSnapshot(ctx, func(tx *sql.Tx) error {
		result, readErr = getSessionSnapshot(ctx, tx, id, projector)
		return readErr
	})
	return result, err
}

func getSessionSnapshot(ctx context.Context, runner queryRunner, id string,
	projector PriceProjector) (usage.SessionDetail, error) {
	session, err := querySession(ctx, runner, id)
	if err != nil {
		return usage.SessionDetail{}, err
	}
	requests, err := requestsForSession(ctx, runner, id)
	if err != nil {
		return usage.SessionDetail{}, err
	}
	attempts, err := attemptsByRequest(ctx, runner, logicalRequestIDs(requests))
	if err != nil {
		return usage.SessionDetail{}, err
	}
	summaries, err := requestSummaries(ctx, requests, attempts, projector)
	if err != nil {
		return usage.SessionDetail{}, err
	}
	allAttempts := flattenAttempts(requests, attempts)
	summary, err := sessionSummary(ctx, session, summaryCount{int64(len(requests)), int64(len(allAttempts))},
		allAttempts, usage.PricingModeSnapshot, projector)
	if err != nil {
		return usage.SessionDetail{}, err
	}
	evidence, err := loadSessionEvidence(ctx, runner, id)
	return evidence.detail(summary, summaries), err
}

func querySession(ctx context.Context, runner queryRunner, id string) (usage.Session, error) {
	row := runner.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM sessions s WHERE s.id=?", idArg(id))
	session, err := scanSession(row)
	if err != nil {
		return usage.Session{}, fmt.Errorf("get usage session %s: %w", id, err)
	}
	return session, nil
}

// sessionToRequests / sessionToAttempts 从会话走到它的请求和 attempt。调用表没有会话索引:会话行
// 记着全部调用的时间区间,拿它走调用表的时间主键。CROSS JOIN 固定先取会话。
const (
	sessionToRequests = `session_rows owner CROSS JOIN logical_requests r
		ON r.session_row=owner.n AND r.started_at BETWEEN owner.calls_from AND owner.calls_to`
	sessionToAttempts = `session_rows owner CROSS JOIN network_attempts a
		ON a.session_row=owner.n AND a.started_at BETWEEN owner.calls_from AND owner.calls_to`
)

func requestsForSession(ctx context.Context, runner queryRunner, sessionID string) ([]usage.LogicalRequest, error) {
	rows, err := runner.QueryContext(ctx, "SELECT "+requestColumns+" FROM "+sessionToRequests+
		" WHERE owner.uid=? ORDER BY r.started_at,r.id", idArg(sessionID))
	if err != nil {
		return nil, fmt.Errorf("query session requests %s: %w", sessionID, err)
	}
	defer rows.Close()
	items := make([]usage.LogicalRequest, 0)
	for rows.Next() {
		request, err := scanRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session request %s: %w", sessionID, err)
		}
		items = append(items, request)
	}
	return items, rows.Err()
}

func logicalRequestIDs(requests []usage.LogicalRequest) []string {
	ids := make([]string, len(requests))
	for index := range requests {
		ids[index] = requests[index].ID
	}
	return ids
}

func requestSummaries(ctx context.Context, requests []usage.LogicalRequest,
	attempts map[string][]usage.NetworkAttempt, projector PriceProjector) ([]usage.RequestSummary, error) {
	items := make([]usage.RequestSummary, 0, len(requests))
	for _, request := range requests {
		summary, err := requestSummary(ctx, request, attempts[request.ID], usage.PricingModeSnapshot, projector)
		if err != nil {
			return nil, err
		}
		items = append(items, summary)
	}
	return items, nil
}

func flattenAttempts(requests []usage.LogicalRequest, grouped map[string][]usage.NetworkAttempt) []usage.NetworkAttempt {
	items := make([]usage.NetworkAttempt, 0)
	for _, request := range requests {
		items = append(items, grouped[request.ID]...)
	}
	return items
}

// GetRequest loads attempts and evidence metadata without prefetching CAS.
func (store *Store) GetRequest(ctx context.Context, id string, projector PriceProjector) (usage.RequestDetail, error) {
	id = usage.CompactID(id)
	var result usage.RequestDetail
	var readErr error
	err := store.withReadSnapshot(ctx, func(tx *sql.Tx) error {
		result, readErr = getRequestSnapshot(ctx, tx, id, projector)
		return readErr
	})
	return result, err
}

func getRequestSnapshot(ctx context.Context, runner queryRunner, id string,
	projector PriceProjector) (usage.RequestDetail, error) {
	request, err := queryRequest(ctx, runner, id)
	if err != nil {
		return usage.RequestDetail{}, err
	}
	grouped, err := attemptsByRequest(ctx, runner, []string{id})
	if err != nil {
		return usage.RequestDetail{}, err
	}
	attempts := grouped[id]
	summary, err := requestSummary(ctx, request, attempts, usage.PricingModeSnapshot, projector)
	if err != nil {
		return usage.RequestDetail{}, err
	}
	evidence, err := loadRequestEvidence(ctx, runner, id)
	return evidence.detail(summary, attempts), err
}

func queryRequest(ctx context.Context, runner queryRunner, id string) (usage.LogicalRequest, error) {
	row := runner.QueryRowContext(ctx, "SELECT "+requestColumns+" FROM logical_requests r WHERE r.id=?", idArg(id))
	request, err := scanRequest(row)
	if err != nil {
		return usage.LogicalRequest{}, fmt.Errorf("get usage request %s: %w", id, err)
	}
	return request, nil
}
