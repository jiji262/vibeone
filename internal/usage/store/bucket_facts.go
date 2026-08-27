package store

import (
	"context"
	"database/sql"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

func queryAllAggregateFacts(ctx context.Context, tx *sql.Tx) ([]aggregateFact, error) {
	provenance, err := queryFactProvenance(ctx, tx)
	if err != nil {
		return nil, err
	}
	facts, err := queryRequestAggregateFacts(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := attachRequestLatencies(ctx, tx, latencyAttachQuery{facts: facts}); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+sessionColumns+`,
		EXISTS(SELECT 1 FROM logical_requests r WHERE r.session_id=s.id) FROM sessions s`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		session, hasRequests, err := scanCachedSession(rows)
		if err != nil {
			return nil, err
		}
		if !sessionCarriesActivity(session) {
			continue
		}
		fact := sessionAggregateFact(session)
		if hasRequests {
			fact.fact.TokenUsage = aggregate.TokenUsage{}
		}
		fact.provenance = appendProvenance(provenance["session\x00"+session.ID], session.SourceID)
		facts = append(facts, fact)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	attachRequestProvenance(facts, provenance)
	legacy, err := queryLegacyAggregateFacts(ctx, tx)
	return append(facts, legacy...), err
}

func attachRequestProvenance(facts []aggregateFact, provenance map[string][]string) {
	for index := range facts {
		if !facts[index].request {
			continue
		}
		facts[index].provenance = appendProvenance(provenance["request\x00"+facts[index].requestID],
			facts[index].fact.Source)
	}
}

func queryRequestAggregateFacts(ctx context.Context, tx *sql.Tx) ([]aggregateFact, error) {
	query := "SELECT " + requestColumns + `,COALESCE(s.project,''),m.cost,
		COALESCE(m.total_attempts,0)>0 AND m.total_attempts=m.priced_attempts,
		COALESCE(m.priced_attempts,0),COALESCE(m.total_attempts,0),
		COALESCE(m.priced_tokens,0),COALESCE(m.total_tokens,0),COALESCE(m.errors,0)
		FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id LEFT JOIN (` +
		attemptMetricsSQL + `) m ON m.request_id=r.id ORDER BY r.started_at,r.id`
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]aggregateFact, 0)
	for rows.Next() {
		fact, err := scanRequestAggregateFact(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, fact)
	}
	return items, rows.Err()
}

func scanRequestAggregateFact(scanner rowScanner) (aggregateFact, error) {
	request, project, cost, covered, coverage, errors, err := scanRequestProjectMetrics(scanner)
	if err != nil {
		return aggregateFact{}, err
	}
	fact := requestAggregateFact(request, project, cost, covered)
	if cost != nil && *cost > 0 {
		fact.knownCostMicroUSD = *cost
	}
	fact.priceCoverage = coverage
	fact.kpis = usage.DashboardKPIs{Requests: 1, Attempts: coverage.TotalAttempts,
		Retries: retryCount(coverage.TotalAttempts), Errors: errors}
	return fact, nil
}

const attemptMetricsSQL = `SELECT request_id,
	SUM(CASE WHEN cost_covered=1 AND cost_micro_usd IS NOT NULL THEN cost_micro_usd ELSE 0 END) cost,
	SUM(CASE WHEN cost_covered=1 THEN 1 ELSE 0 END) priced_attempts,COUNT(*) total_attempts,
	SUM(CASE WHEN cost_covered=1 THEN COALESCE(input_non_cached,0)+COALESCE(input_cache_read,0)+
	COALESCE(input_cache_write,0)+COALESCE(input_cache_write_5m,0)+COALESCE(input_cache_write_1h,0)+
	COALESCE(input_cache_write_unknown,0)+COALESCE(output_non_reasoning,0)+COALESCE(output_reasoning,0) ELSE 0 END) priced_tokens,
	SUM(COALESCE(input_non_cached,0)+COALESCE(input_cache_read,0)+COALESCE(input_cache_write,0)+
	COALESCE(input_cache_write_5m,0)+COALESCE(input_cache_write_1h,0)+COALESCE(input_cache_write_unknown,0)+
	COALESCE(output_non_reasoning,0)+COALESCE(output_reasoning,0)) total_tokens,
	SUM(CASE WHEN error<>'' OR http_status>=400 OR status='error' THEN 1 ELSE 0 END) errors
	FROM network_attempts GROUP BY request_id`

func scanCachedSession(scanner rowScanner) (usage.Session, bool, error) {
	var hasRequests bool
	session, err := scanSessionWithExtra(scanner, &hasRequests)
	return session, hasRequests, err
}

func retryCount(attempts int64) int64 {
	if attempts > 1 {
		return attempts - 1
	}
	return 0
}
