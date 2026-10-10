package store

import (
	"context"
	"fmt"
	"math"

	"cursor/internal/usage"
)

type summaryCount struct {
	requests int64
	attempts int64
}

func sessionIDs(items []usage.SessionSummary) []string {
	ids := make([]string, len(items))
	for index := range items {
		ids[index] = items[index].Session.ID
	}
	return ids
}

func requestIDs(items []usage.RequestSummary) []string {
	ids := make([]string, len(items))
	for index := range items {
		ids[index] = items[index].Request.ID
	}
	return ids
}

func sessionSummaryCounts(ctx context.Context, runner queryRunner, ids []string) (map[string]summaryCount, error) {
	counts := make(map[string]summaryCount, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	statement, args := sessionSummaryCountStatement(ids)
	rows, err := runner.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("summarize usage sessions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count summaryCount
		if err := rows.Scan(&id, &count.requests, &count.attempts); err != nil {
			return nil, fmt.Errorf("scan usage session summary: %w", err)
		}
		counts[id] = count
	}
	return counts, rows.Err()
}

func sessionSummaryCountStatement(ids []string) (string, []any) {
	statement := `SELECT r.session_id,COUNT(DISTINCT r.id),COUNT(a.id)
		FROM logical_requests r LEFT JOIN network_attempts a ON a.request_id=r.id
		WHERE r.session_id IN (` + placeholders(len(ids)) + `) GROUP BY r.session_id`
	return statement, stringArgs(ids)
}

func attemptsByRequest(ctx context.Context, runner queryRunner, ids []string) (map[string][]usage.NetworkAttempt, error) {
	grouped := make(map[string][]usage.NetworkAttempt, len(ids))
	if len(ids) == 0 {
		return grouped, nil
	}
	statement, args := attemptsByRequestStatement(ids)
	rows, err := runner.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("query request attempts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		attempt, err := scanAttempt(rows)
		if err != nil {
			return nil, fmt.Errorf("scan request attempt: %w", err)
		}
		grouped[attempt.RequestID] = append(grouped[attempt.RequestID], attempt)
	}
	return grouped, rows.Err()
}

func attemptsByRequestStatement(ids []string) (string, []any) {
	statement := "SELECT " + attemptColumns + ` FROM network_attempts a
		WHERE a.request_id IN (` + placeholders(len(ids)) + `)
		ORDER BY a.request_id,a.attempt_number,a.id`
	return statement, stringArgs(ids)
}

func attemptsBySession(ctx context.Context, runner queryRunner, ids []string) (map[string][]usage.NetworkAttempt, error) {
	grouped := make(map[string][]usage.NetworkAttempt, len(ids))
	if len(ids) == 0 {
		return grouped, nil
	}
	statement, args := attemptsBySessionStatement(ids)
	rows, err := runner.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("query session attempts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID string
		attempt, err := scanAttemptFrom(rows, []any{&sessionID})
		if err != nil {
			return nil, fmt.Errorf("scan session attempt: %w", err)
		}
		grouped[sessionID] = append(grouped[sessionID], attempt)
	}
	return grouped, rows.Err()
}

func attemptsBySessionStatement(ids []string) (string, []any) {
	statement := "SELECT " + attemptColumns + `,r.session_id FROM network_attempts a
		JOIN logical_requests r ON r.id=a.request_id WHERE r.session_id IN (` + placeholders(len(ids)) + `)
		ORDER BY r.session_id,a.started_at,a.id`
	return statement, stringArgs(ids)
}

type projectedCostSummary struct {
	complete *int64
	known    int64
	coverage usage.PriceCoverage
}

func projectedCost(ctx context.Context, attempts []usage.NetworkAttempt, mode usage.PricingMode, projector PriceProjector) (*int64, usage.PriceCoverage, error) {
	summary, err := summarizeProjectedCost(ctx, attempts, mode, projector)
	return summary.complete, summary.coverage, err
}

func summarizeProjectedCost(ctx context.Context, attempts []usage.NetworkAttempt, mode usage.PricingMode, projector PriceProjector) (projectedCostSummary, error) {
	result := projectedCostSummary{coverage: usage.PriceCoverage{TotalAttempts: int64(len(attempts))}}
	allCovered := len(attempts) > 0
	for _, attempt := range attempts {
		result.coverage.TotalTokens = saturatingAdd(result.coverage.TotalTokens, tokenTotal(attempt.TokenUsage))
		cost, covered, err := projectAttempt(ctx, attempt, mode, projector)
		if err != nil {
			return result, err
		}
		if !covered || cost == nil || *cost < 0 {
			allCovered = false
			continue
		}
		result.coverage.PricedAttempts++
		result.coverage.PricedTokens = saturatingAdd(result.coverage.PricedTokens, tokenTotal(attempt.TokenUsage))
		result.known = saturatingAdd(result.known, *cost)
		if mode == usage.PricingModeSnapshot {
			addApproximateCoverage(&result.coverage, attempt, *cost)
		}
	}
	if allCovered {
		result.complete = usage.Int64(result.known)
	}
	return result, nil
}

func projectAttempt(ctx context.Context, attempt usage.NetworkAttempt, mode usage.PricingMode, projector PriceProjector) (*int64, bool, error) {
	if mode == usage.PricingModeSnapshot {
		return attempt.CostMicroUSD, attempt.CostCovered, nil
	}
	if projector == nil {
		return nil, false, nil
	}
	cost, covered, err := projector.ProjectAttempt(ctx, attempt)
	if err != nil {
		return nil, false, fmt.Errorf("project current price for attempt %s: %w", attempt.ID, err)
	}
	return cost, covered, nil
}

func saturatingAdd(total, value int64) int64 {
	if value <= 0 {
		return total
	}
	if total > math.MaxInt64-value {
		return math.MaxInt64
	}
	return total + value
}
