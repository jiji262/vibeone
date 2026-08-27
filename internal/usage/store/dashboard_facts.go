package store

import (
	"context"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

type dashboardFacts struct {
	sessions []usage.Session
	requests []usage.LogicalRequest
	attempts []usage.NetworkAttempt
	facts    []aggregateFact
}

func (store *Store) loadDashboardFacts(ctx context.Context, filter usage.DashboardFilter, projector PriceProjector) (dashboardFacts, error) {
	data := dashboardFacts{}
	sessions, err := store.filteredSessions(ctx, filter)
	if err != nil {
		return data, err
	}
	requests, projects, err := store.filteredRequestsWithProjects(ctx, filter)
	if err != nil {
		return data, err
	}
	data.sessions, data.requests = sessions, requests
	attempts, err := store.filteredAttempts(ctx, filter)
	if err != nil {
		return data, err
	}
	data.attempts = attempts
	byRequest := make(map[string][]usage.NetworkAttempt)
	for _, attempt := range attempts {
		byRequest[attempt.RequestID] = append(byRequest[attempt.RequestID], attempt)
	}
	for _, request := range requests {
		requestAttempts := byRequest[request.ID]
		cost, err := summarizeProjectedCost(ctx, requestAttempts, filter.PricingMode, projector)
		if err != nil {
			return data, err
		}
		fact := requestAggregateFact(request, projects[request.ID], cost.complete, cost.complete != nil)
		fact.knownCostMicroUSD = cost.known
		fact.priceCoverage = cost.coverage
		data.facts = append(data.facts, fact)
	}
	withRequests, err := store.sessionsWithRequests(ctx)
	if err != nil {
		return data, err
	}
	for _, session := range sessions {
		if !withRequests[session.ID] {
			if sessionCarriesActivity(session) {
				data.facts = append(data.facts, sessionAggregateFact(session))
			}
		}
	}
	return data, nil
}

func (store *Store) filteredRequestsWithProjects(ctx context.Context, filter usage.DashboardFilter) ([]usage.LogicalRequest, map[string]string, error) {
	where := requestFilter(filter)
	rows, err := store.db.QueryContext(ctx, "SELECT "+requestColumns+`,COALESCE(s.project,'')
		FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id WHERE `+where.clause+
		" ORDER BY r.started_at DESC,r.id DESC", where.args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query dashboard request projects: %w", err)
	}
	defer rows.Close()
	items, projects := make([]usage.LogicalRequest, 0), make(map[string]string)
	for rows.Next() {
		item, project, err := scanRequestProject(rows)
		if err != nil {
			return nil, nil, err
		}
		items, projects[item.ID] = append(items, item), project
	}
	return items, projects, rows.Err()
}

func (store *Store) filteredAttempts(ctx context.Context, filter usage.DashboardFilter) ([]usage.NetworkAttempt, error) {
	return filteredAttemptsFrom(ctx, store.db, filter)
}

func filteredAttemptsFrom(ctx context.Context, db sqlQueryer, filter usage.DashboardFilter) ([]usage.NetworkAttempt, error) {
	where := requestFilter(filter)
	rows, err := db.QueryContext(ctx, "SELECT "+attemptColumns+` FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id LEFT JOIN sessions s ON s.id=r.session_id
		WHERE `+where.clause+" ORDER BY a.started_at,a.id", where.args...)
	if err != nil {
		return nil, fmt.Errorf("query dashboard attempts: %w", err)
	}
	defer rows.Close()
	items := make([]usage.NetworkAttempt, 0)
	for rows.Next() {
		item, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) sessionsWithRequests(ctx context.Context) (map[string]bool, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT DISTINCT session_id FROM logical_requests WHERE session_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("query sessions with requests: %w", err)
	}
	defer rows.Close()
	items := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		items[id] = true
	}
	return items, rows.Err()
}

func (store *Store) filteredSessions(ctx context.Context, filter usage.DashboardFilter) ([]usage.Session, error) {
	where := sessionFilter(filter)
	rows, err := store.db.QueryContext(ctx, "SELECT "+sessionColumns+
		" FROM sessions s WHERE "+where.clause+" ORDER BY s.ended_at DESC,s.id DESC", where.args...)
	if err != nil {
		return nil, fmt.Errorf("query dashboard sessions: %w", err)
	}
	defer rows.Close()
	items := make([]usage.Session, 0)
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (store *Store) filteredRequests(ctx context.Context, filter usage.DashboardFilter) ([]usage.LogicalRequest, error) {
	where := requestFilter(filter)
	rows, err := store.db.QueryContext(ctx, "SELECT "+requestColumns+` FROM logical_requests r
		LEFT JOIN sessions s ON s.id=r.session_id WHERE `+where.clause+
		" ORDER BY r.started_at DESC,r.id DESC", where.args...)
	if err != nil {
		return nil, fmt.Errorf("query dashboard requests: %w", err)
	}
	defer rows.Close()
	items := make([]usage.LogicalRequest, 0)
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// sessionCarriesActivity 挡住空壳会话。OTel 遥测通道推来的事件带 session id 却
// 不带任何活动,采集层为了让事件有父级必须把它们物化成会话(realtime 的最小
// 相关性契约),结果「会话数」被虚高——真机今天 107 个会话里 42 个是这种壳。
// 判据与来源无关:有 token、有消息、或有时长,三者居其一才算一次真实会话。
func sessionCarriesActivity(session usage.Session) bool {
	// 刻意不把 EndedAt>StartedAt 当作活动:遥测骨架的首尾就是两个事件的时间差
	// (真机实测 0~1 秒),照样能过关。会话「有多长」不能证明它「做过什么」。
	return session.MessageCount > 0 || session.UserMessageCount > 0 ||
		session.ActiveSeconds > 0 || tokenTotal(session.TokenUsage) > 0
}

func sessionAggregateFact(session usage.Session) aggregateFact {
	return aggregateFact{fact: aggregate.Fact{Source: session.SourceID, Model: session.PrimaryModel,
		Project: session.Project, Terminal: session.Terminal.ID, At: session.StartedAt,
		TokenUsage: aggregateTokens(session.TokenUsage)}, device: session.Device.ID,
		captureLevel: session.CaptureLevel, kpis: usage.DashboardKPIs{Sessions: 1,
			ActiveSeconds: session.ActiveSeconds, TotalSeconds: int64(session.EndedAt.Sub(session.StartedAt) / time.Second),
			TotalMessages: session.MessageCount, UserMessages: session.UserMessageCount}}
}

func requestAggregateFact(request usage.LogicalRequest, project string, cost *int64, covered bool) aggregateFact {
	return aggregateFact{fact: aggregate.Fact{Source: request.SourceID, Model: request.Model,
		Project: project, Terminal: request.Terminal.ID, At: request.StartedAt,
		TokenUsage: aggregateTokens(request.TokenUsage), CostMicroUSD: cost, CostCovered: covered},
		device: request.Device.ID, captureLevel: request.CaptureLevel, request: true, requestID: request.ID}
}

func aggregateTokens(tokens usage.TokenUsage) aggregate.TokenUsage {
	return aggregate.TokenUsage{InputNonCached: tokens.InputNonCached, InputCacheRead: tokens.InputCacheRead,
		CacheWrite: tokens.InputCacheWrite, InputCacheWrite5m: tokens.InputCacheWrite5m,
		InputCacheWrite1h: tokens.InputCacheWrite1h, InputCacheWriteUnknown: tokens.InputCacheWriteUnknown,
		OutputNonReasoning: tokens.OutputNonReasoning, OutputReasoning: tokens.OutputReasoning}
}

func usageTokens(tokens aggregate.TokenUsage) usage.TokenUsage {
	return usage.TokenUsage{InputNonCached: tokens.InputNonCached, InputCacheRead: tokens.InputCacheRead,
		InputCacheWrite: tokens.CacheWrite, InputCacheWrite5m: tokens.InputCacheWrite5m,
		InputCacheWrite1h: tokens.InputCacheWrite1h, InputCacheWriteUnknown: tokens.InputCacheWriteUnknown,
		OutputNonReasoning: tokens.OutputNonReasoning, OutputReasoning: tokens.OutputReasoning}
}
