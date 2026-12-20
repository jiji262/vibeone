package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

func queryDashboardTotals(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter) (usage.DashboardKPIs, error) {
	var totals usage.DashboardKPIs
	sessions := sessionFilter(filter)
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(active_seconds),0),
		COALESCE(SUM(MAX(0,ended_at-started_at)/1000000),0),COALESCE(SUM(message_count),0),
		COALESCE(SUM(user_message_count),0) FROM sessions s WHERE `+sessions.clause, sessions.args...).
		Scan(&totals.Sessions, &totals.ActiveSeconds, &totals.TotalSeconds,
			&totals.TotalMessages, &totals.UserMessages)
	if err != nil {
		return totals, fmt.Errorf("query usage session totals: %w", err)
	}
	requests := requestFilter(filter)
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM logical_requests r
		LEFT JOIN sessions s ON s.session_row=r.session_row WHERE `+requests.clause, requests.args...).Scan(&totals.Requests); err != nil {
		return totals, fmt.Errorf("query usage request total: %w", err)
	}
	attemptTotals, err := queryAttemptTotals(ctx, tx, requests)
	if err != nil {
		return totals, err
	}
	mergeDashboardKPIs(&totals, attemptTotals)
	tokens, err := queryDashboardTokens(ctx, tx, sessions, requests)
	if err != nil {
		return totals, err
	}
	totals.TokenUsage = tokens
	legacy, err := filteredLegacyFacts(ctx, tx, filter)
	if err != nil {
		return totals, err
	}
	for _, item := range legacy {
		mergeTokenUsage(&totals.TokenUsage, usageTokens(item.fact.TokenUsage))
		totals.Requests = saturatingAdd(totals.Requests, item.legacyCalls)
	}
	return totals, nil
}

func queryAttemptTotals(ctx context.Context, tx *sql.Tx, requests queryFilter) (usage.DashboardKPIs, error) {
	var totals usage.DashboardKPIs
	// Attempts, errors, retries, cost, and coverage include synthetic inferred attempts.
	// Latency only represents attempts backed by request or transport timing evidence.
	query := `SELECT COALESCE(SUM(attempt_count),0),COALESCE(SUM(error_count),0),
		COALESCE(SUM(CASE WHEN attempt_count>1 THEN attempt_count-1 ELSE 0 END),0) FROM (
		SELECT r.id,COUNT(a.id) attempt_count,COALESCE(SUM(CASE WHEN a.error<>'' OR a.http_status>=400
		OR a.status='error' THEN 1 ELSE 0 END),0) error_count FROM logical_requests r
		LEFT JOIN sessions s ON s.session_row=r.session_row LEFT JOIN network_attempts a ON a.request_id=r.id
		WHERE ` + requests.clause + ` GROUP BY r.id)`
	if err := tx.QueryRowContext(ctx, query, requests.args...).Scan(&totals.Attempts, &totals.Errors, &totals.Retries); err != nil {
		return totals, fmt.Errorf("query usage attempt totals: %w", err)
	}
	p95, err := queryAttemptLatencyP95(ctx, tx, requests)
	if err != nil {
		return totals, err
	}
	totals.P95LatencyMillis = p95
	return totals, nil
}

func queryAttemptLatencyP95(ctx context.Context, tx *sql.Tx, requests queryFilter) (int64, error) {
	latencyWhere := requests.clause + ` AND a.capture_level IN (?,?) AND a.ended_at>=a.started_at`
	args := append(append([]any(nil), requests.args...),
		usage.CaptureLevelRequestReported, usage.CaptureLevelTransportFull)
	var count int64
	countSQL := `SELECT COUNT(*) FROM network_attempts a JOIN logical_requests r ON r.id=a.request_id
		LEFT JOIN sessions s ON s.session_row=r.session_row WHERE ` + latencyWhere
	if err := tx.QueryRowContext(ctx, countSQL, args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("count usage latency attempts: %w", err)
	}
	if count == 0 {
		return 0, nil
	}
	offset := (95*count+99)/100 - 1
	latencySQL := `SELECT MAX(0,(a.ended_at-a.started_at)/1000) FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id LEFT JOIN sessions s ON s.session_row=r.session_row
		WHERE ` + latencyWhere + ` ORDER BY MAX(0,a.ended_at-a.started_at),a.id LIMIT 1 OFFSET ?`
	args = append(args, offset)
	var p95 int64
	if err := tx.QueryRowContext(ctx, latencySQL, args...).Scan(&p95); err != nil {
		return 0, fmt.Errorf("query usage p95 latency: %w", err)
	}
	return p95, nil
}

func queryDashboardTokens(ctx context.Context, tx *sql.Tx, sessions, requests queryFilter) (usage.TokenUsage, error) {
	query := `SELECT SUM(input_non_cached),SUM(input_cache_read),SUM(input_cache_write),
		SUM(input_cache_write_5m),SUM(input_cache_write_1h),SUM(input_cache_write_unknown),
		SUM(output_non_reasoning),SUM(output_reasoning) FROM (
		SELECT ` + tokenColumns("r") + ` FROM logical_requests r LEFT JOIN sessions s ON s.session_row=r.session_row WHERE ` + requests.clause +
		` UNION ALL SELECT ` + tokenColumns("s") + ` FROM sessions s WHERE ` + sessions.clause +
		` AND s.request_count=0)`
	args := append(append([]any(nil), requests.args...), sessions.args...)
	var tokens nullableTokens
	if err := tx.QueryRowContext(ctx, query, args...).Scan(tokens.destinations()...); err != nil {
		return usage.TokenUsage{}, fmt.Errorf("query usage token totals: %w", err)
	}
	return tokens.usage(), nil
}

func tokenColumns(alias string) string {
	prefix := alias + "."
	return prefix + `input_non_cached,` + prefix + `input_cache_read,` + prefix + `input_cache_write,` +
		prefix + `input_cache_write_5m,` + prefix + `input_cache_write_1h,` + prefix + `input_cache_write_unknown,` +
		prefix + `output_non_reasoning,` + prefix + `output_reasoning`
}

func queryDashboardCost(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter, projector PriceProjector) (*int64, usage.PriceCoverage, error) {
	if filter.PricingMode == usage.PricingModeCurrent {
		attempts, err := filteredAttemptsFrom(ctx, tx, filter)
		if err != nil {
			return nil, usage.PriceCoverage{}, err
		}
		return projectedCost(ctx, attempts, filter.PricingMode, projector)
	}
	requests := requestFilter(filter)
	query := `SELECT SUM(a.cost_micro_usd),COALESCE(SUM(a.cost_covered),0),COUNT(*),
		COALESCE(SUM(CASE WHEN a.cost_covered=1 THEN ` + attemptTokenExpression("a") + ` ELSE 0 END),0),
		COALESCE(SUM(` + attemptTokenExpression("a") + `),0) FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id LEFT JOIN sessions s ON s.session_row=r.session_row
		WHERE ` + requests.clause
	var cost sql.NullInt64
	var coverage usage.PriceCoverage
	if err := tx.QueryRowContext(ctx, query, requests.args...).Scan(&cost, &coverage.PricedAttempts,
		&coverage.TotalAttempts, &coverage.PricedTokens, &coverage.TotalTokens); err != nil {
		return nil, coverage, fmt.Errorf("query usage price coverage: %w", err)
	}
	if coverage.TotalAttempts == 0 || coverage.PricedAttempts != coverage.TotalAttempts {
		return nil, coverage, nil
	}
	return optionalInt(cost), coverage, nil
}

func attemptTokenExpression(alias string) string {
	prefix := alias + "."
	return `COALESCE(` + prefix + `input_non_cached,0)+COALESCE(` + prefix + `input_cache_read,0)+
		COALESCE(` + prefix + `input_cache_write,0)+COALESCE(` + prefix + `input_cache_write_5m,0)+
		COALESCE(` + prefix + `input_cache_write_1h,0)+COALESCE(` + prefix + `input_cache_write_unknown,0)+
		COALESCE(` + prefix + `output_non_reasoning,0)+COALESCE(` + prefix + `output_reasoning,0)`
}
