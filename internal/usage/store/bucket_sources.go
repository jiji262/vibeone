package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

func queryFactProvenance(ctx context.Context, tx *sql.Tx) (map[string][]string, error) {
	// 推导出来的 attempt 编号里就带着请求编号,其余的按自己的编号查。
	rows, err := tx.QueryContext(ctx, `SELECT o.subject_type,o.subject_id,o.source_tool,o.kind,
		CASE WHEN o.subject_type<>'attempt' THEN '' WHEN o.subject_id LIKE 'inferred:%' THEN substr(o.subject_id,length('inferred:')+1)
		ELSE COALESCE((SELECT a.request_id FROM network_attempts a WHERE a.attempt_uid=o.subject_id),'') END FROM observations o`)
	if err != nil {
		return nil, fmt.Errorf("query usage provenance: %w", err)
	}
	return scanFactProvenance(rows)
}

func queryFactProvenanceBetween(ctx context.Context, tx *sql.Tx,
	window *latencyTimeRange) (map[string][]string, error) {
	if window == nil {
		return queryFactProvenance(ctx, tx)
	}
	args := []any{timestamp(window.start), timestamp(window.end), timestamp(window.start),
		timestamp(window.end), timestamp(window.start), timestamp(window.end)}
	rows, err := tx.QueryContext(ctx, boundedFactProvenanceSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("query bounded usage provenance: %w", err)
	}
	return scanFactProvenance(rows)
}

const boundedFactProvenanceSQL = `
	SELECT o.subject_type,o.subject_id,o.source_tool,o.kind,''
	FROM sessions s CROSS JOIN observations o INDEXED BY observations_subject_source_time_idx
	 ON o.subject_id=s.id AND o.subject_type='session'
	WHERE s.started_at>=? AND s.started_at<?
	UNION ALL
	SELECT o.subject_type,o.subject_id,o.source_tool,o.kind,''
	FROM logical_requests r CROSS JOIN observations o INDEXED BY observations_subject_source_time_idx
	 ON o.subject_id=r.id AND o.subject_type='request'
	WHERE r.started_at>=? AND r.started_at<?
	UNION ALL
	SELECT o.subject_type,o.subject_id,o.source_tool,o.kind,a.request_id
	FROM logical_requests r CROSS JOIN network_attempts a
	 ON a.request_id=r.id CROSS JOIN observations o INDEXED BY observations_subject_source_time_idx
	 ON o.subject_id=a.id AND o.subject_type='attempt'
	WHERE r.started_at>=? AND r.started_at<?`

func scanFactProvenance(rows *sql.Rows) (map[string][]string, error) {
	defer rows.Close()
	items := make(map[string][]string)
	for rows.Next() {
		var kind, id, source, evidence, requestID string
		if err := rows.Scan(&kind, &id, &source, &evidence, &requestID); err != nil {
			return nil, err
		}
		if kind == "attempt" && requestID != "" {
			kind, id = "request", requestID
		}
		key := kind + "\x00" + id
		items[key] = appendProvenance(items[key], source, evidence)
	}
	return items, rows.Err()
}

func queryLegacyAggregateFacts(ctx context.Context, tx *sql.Tx) ([]aggregateFact, error) {
	return queryLegacyAggregateFactsBetween(ctx, tx, nil)
}

func queryLegacyAggregateFactsBetween(ctx context.Context, tx *sql.Tx,
	window *latencyTimeRange) ([]aggregateFact, error) {
	query := `SELECT source_tool,usage_date,timezone,provider_calls,
		input_non_cached,input_cache_read,input_cache_write,input_cache_write_5m,
		input_cache_write_1h,input_cache_write_unknown,output_non_reasoning,output_reasoning
		FROM legacy_usage_daily`
	args := []any{}
	if window != nil {
		query += ` WHERE usage_date>=? AND usage_date<=?`
		args = append(args, window.start.Add(-15*time.Hour).Format("2006-01-02"),
			window.end.Add(15*time.Hour).Format("2006-01-02"))
	}
	query += ` ORDER BY usage_date,source_tool`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query legacy usage buckets: %w", err)
	}
	defer rows.Close()
	items := make([]aggregateFact, 0)
	for rows.Next() {
		item, err := scanLegacyAggregateFact(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanLegacyAggregateFact(scanner rowScanner) (aggregateFact, error) {
	var source, date, timezone string
	var calls int64
	var tokens nullableTokens
	destinations := []any{&source, &date, &timezone, &calls}
	destinations = append(destinations, tokens.destinations()...)
	if err := scanner.Scan(destinations...); err != nil {
		return aggregateFact{}, fmt.Errorf("scan legacy usage bucket: %w", err)
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return aggregateFact{}, err
	}
	at, err := time.ParseInLocation("2006-01-02", date, location)
	if err != nil {
		return aggregateFact{}, err
	}
	usageTokens := tokens.usage()
	return aggregateFact{fact: aggregate.Fact{Source: source, At: at.UTC(),
		TokenUsage: aggregateTokens(usageTokens)}, captureLevel: usage.CaptureLevelSessionOnly,
		provenance: []string{source, "legacy"}, legacyCalls: calls,
		kpis: usage.DashboardKPIs{Requests: calls}}, nil
}

func mergePriceCoverage(total *usage.PriceCoverage, item usage.PriceCoverage) {
	total.PricedAttempts = saturatingAdd(total.PricedAttempts, item.PricedAttempts)
	total.TotalAttempts = saturatingAdd(total.TotalAttempts, item.TotalAttempts)
	total.PricedTokens = saturatingAdd(total.PricedTokens, item.PricedTokens)
	total.TotalTokens = saturatingAdd(total.TotalTokens, item.TotalTokens)
	total.ApproximateAttempts = saturatingAdd(total.ApproximateAttempts, item.ApproximateAttempts)
	total.ApproximateCostMicroUSD = saturatingAdd(total.ApproximateCostMicroUSD, item.ApproximateCostMicroUSD)
}

func filteredLegacyFacts(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter) ([]aggregateFact, error) {
	items, err := queryLegacyAggregateFacts(ctx, tx)
	if err != nil {
		return nil, err
	}
	result := make([]aggregateFact, 0, len(items))
	for _, item := range items {
		if legacyMatchesFilter(item, filter) {
			result = append(result, item)
		}
	}
	return result, nil
}

func legacyMatchesFilter(item aggregateFact, filter usage.DashboardFilter) bool {
	if item.fact.At.Before(filter.FromUTC) || !item.fact.At.Before(filter.ToUTC) {
		return false
	}
	if !containsOrEmpty(filter.Tools, item.fact.Source) || !matchesAnyOrEmpty(filter.ProvenanceSources, item.provenance) {
		return false
	}
	if len(filter.Models)+len(filter.Projects)+len(filter.Devices)+len(filter.Terminals) > 0 {
		return false
	}
	return len(filter.CaptureLevels) == 0 || captureContains(filter.CaptureLevels, usage.CaptureLevelSessionOnly)
}

func containsOrEmpty(items []string, value string) bool {
	if len(items) == 0 {
		return true
	}
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func matchesAnyOrEmpty(filter, values []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, item := range filter {
		if containsOrEmpty(values, item) && len(values) > 0 {
			return true
		}
	}
	return false
}

func captureContains(items []usage.CaptureLevel, value usage.CaptureLevel) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}
