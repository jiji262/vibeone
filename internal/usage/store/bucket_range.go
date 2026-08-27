package store

import (
	"context"
	"database/sql"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

func (store *Store) rebuildBucketStartTx(ctx context.Context, tx *sql.Tx, location *time.Location,
	version string, start time.Time) error {
	end := nextBucketStart(start, location)
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_buckets WHERE timezone=? AND aggregation_version=?
		AND bucket_start_utc=?`, location.String(), version, timestamp(start)); err != nil {
		return err
	}
	facts, err := queryAggregateFactsBetween(ctx, tx, latencyTimeRange{start, end})
	if err != nil {
		return err
	}
	for dimensions, items := range groupAggregateFacts(facts) {
		values := cacheGroupValues(items, location)
		for _, bucket := range aggregate.BuildBuckets(values.facts, aggregate.Options{Location: location, Version: version}) {
			if !bucket.StartAt.Equal(start) {
				continue
			}
			key := timestamp(start)
			metrics := cachedBucketMetrics{Bucket: bucket, Kpis: values.kpis[key],
				PriceCoverage: values.coverage[key], KnownCostMicroUSD: values.knownCosts[key],
				LatencyMillis: values.latencies[key]}
			metrics.Kpis.P95LatencyMillis = percentile95(append([]int64(nil), metrics.LatencyMillis...))
			if err := insertCachedBucket(ctx, tx, dimensions, metrics); err != nil {
				return err
			}
		}
	}
	return nil
}

func queryAggregateFactsBetween(ctx context.Context, tx *sql.Tx,
	window latencyTimeRange) ([]aggregateFact, error) {
	sources, err := loadAggregateFactSources(ctx, tx, &window)
	if err != nil {
		return nil, err
	}
	return queryAggregateFactsWindow(ctx, tx, aggregateFactWindow{window.start, window.end, sources})
}

type aggregateFactSources struct {
	provenance map[string][]string
	legacy     []aggregateFact
}

type aggregateFactWindow struct {
	start   time.Time
	end     time.Time
	sources aggregateFactSources
}

func loadAggregateFactSources(ctx context.Context, tx *sql.Tx,
	window *latencyTimeRange) (aggregateFactSources, error) {
	provenance, err := queryFactProvenanceBetween(ctx, tx, window)
	if err != nil {
		return aggregateFactSources{}, err
	}
	legacy, err := queryLegacyAggregateFactsBetween(ctx, tx, window)
	return aggregateFactSources{provenance, legacy}, err
}

func queryAggregateFactsWindow(ctx context.Context, tx *sql.Tx, window aggregateFactWindow) ([]aggregateFact, error) {
	facts, err := queryRequestAggregateFactsBetween(ctx, tx, window.start, window.end)
	if err != nil {
		return nil, err
	}
	latencyRange := &latencyTimeRange{start: window.start, end: window.end}
	latencyQuery := latencyAttachQuery{facts: facts, window: latencyRange}
	if err := attachRequestLatencies(ctx, tx, latencyQuery); err != nil {
		return nil, err
	}
	sessions, err := querySessionAggregateFactsWindow(ctx, tx, window)
	if err != nil {
		return nil, err
	}
	facts = append(facts, sessions...)
	attachRequestProvenance(facts, window.sources.provenance)
	for _, item := range window.sources.legacy {
		if !item.fact.At.Before(window.start) && item.fact.At.Before(window.end) {
			facts = append(facts, item)
		}
	}
	return facts, nil
}

func querySessionAggregateFactsWindow(ctx context.Context, tx *sql.Tx,
	window aggregateFactWindow) ([]aggregateFact, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+sessionColumns+`,
		EXISTS(SELECT 1 FROM logical_requests r WHERE r.session_id=s.id) FROM sessions s
		WHERE s.started_at>=? AND s.started_at<?`, timestamp(window.start), timestamp(window.end))
	if err != nil {
		return nil, err
	}
	facts := make([]aggregateFact, 0)
	for rows.Next() {
		session, hasRequests, err := scanCachedSession(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if !sessionCarriesActivity(session) {
			continue
		}
		fact := sessionAggregateFact(session)
		if hasRequests {
			fact.fact.TokenUsage = aggregate.TokenUsage{}
		}
		fact.provenance = appendProvenance(window.sources.provenance["session\x00"+session.ID], session.SourceID)
		facts = append(facts, fact)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return facts, nil
}

func queryRequestAggregateFactsBetween(ctx context.Context, tx *sql.Tx,
	start, end time.Time) ([]aggregateFact, error) {
	metrics := `SELECT a.request_id,SUM(a.cost_micro_usd) cost,
		SUM(CASE WHEN a.cost_covered=1 THEN 1 ELSE 0 END) priced_attempts,COUNT(*) total_attempts,
		SUM(CASE WHEN a.cost_covered=1 THEN ` + attemptTokenExpression("a") + ` ELSE 0 END) priced_tokens,
		SUM(` + attemptTokenExpression("a") + `) total_tokens,
		SUM(CASE WHEN a.error<>'' OR a.http_status>=400 OR a.status='error' THEN 1 ELSE 0 END) errors
		FROM network_attempts a JOIN logical_requests selected ON selected.id=a.request_id
		WHERE selected.started_at>=? AND selected.started_at<? GROUP BY a.request_id`
	query := "SELECT " + requestColumns + `,COALESCE(s.project,''),m.cost,
		COALESCE(m.total_attempts,0)>0 AND m.total_attempts=m.priced_attempts,
		COALESCE(m.priced_attempts,0),COALESCE(m.total_attempts,0),COALESCE(m.priced_tokens,0),
		COALESCE(m.total_tokens,0),COALESCE(m.errors,0) FROM logical_requests r
		LEFT JOIN sessions s ON s.id=r.session_id LEFT JOIN (` + metrics + `) m ON m.request_id=r.id
		WHERE r.started_at>=? AND r.started_at<? ORDER BY r.started_at,r.id`
	args := []any{timestamp(start), timestamp(end), timestamp(start), timestamp(end)}
	rows, err := tx.QueryContext(ctx, query, args...)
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

var _ = usage.PriceCoverage{}
