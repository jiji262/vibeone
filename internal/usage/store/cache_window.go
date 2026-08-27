package store

import (
	"context"
	"database/sql"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

type dashboardRowsQuery struct {
	filter   usage.DashboardFilter
	version  string
	location *time.Location
}

type dashboardRowWindow struct {
	fullFrom time.Time
	fullTo   time.Time
	partial  []latencyTimeRange
}

func readDashboardRows(ctx context.Context, tx *sql.Tx, query dashboardRowsQuery) ([]cachedRow, error) {
	window := dashboardWindow(query.filter, query.location)
	rows := make([]cachedRow, 0)
	if window.fullFrom.Before(window.fullTo) {
		full := query.filter
		full.FromUTC, full.ToUTC = window.fullFrom, window.fullTo
		cached, err := readCachedRows(ctx, tx, full, query.version)
		if err != nil {
			return nil, err
		}
		rows = append(rows, cached...)
	}
	if len(window.partial) == 0 {
		return rows, nil
	}
	for _, partial := range window.partial {
		sources, err := loadAggregateFactSources(ctx, tx, &partial)
		if err != nil {
			return nil, err
		}
		partialQuery := partialDashboardQuery{query, partial, sources}
		items, err := queryPartialDashboardRows(ctx, tx, partialQuery)
		if err != nil {
			return nil, err
		}
		rows = append(rows, items...)
	}
	return rows, nil
}

type partialDashboardQuery struct {
	dashboardRowsQuery
	window  latencyTimeRange
	sources aggregateFactSources
}

func dashboardWindow(filter usage.DashboardFilter, location *time.Location) dashboardRowWindow {
	fromStart := aggregate.BucketStart(filter.FromUTC, location)
	toStart := aggregate.BucketStart(filter.ToUTC, location)
	firstFull, lastFull := fromStart, toStart
	if !filter.FromUTC.Equal(fromStart) {
		firstFull = nextBucketStart(fromStart, location)
	}
	if firstFull.After(lastFull) {
		return dashboardRowWindow{partial: []latencyTimeRange{{start: filter.FromUTC, end: filter.ToUTC}}}
	}
	window := dashboardRowWindow{fullFrom: firstFull, fullTo: lastFull}
	if filter.FromUTC.Before(firstFull) {
		window.partial = append(window.partial, latencyTimeRange{filter.FromUTC, minTime(firstFull, filter.ToUTC)})
	}
	if lastFull.Before(filter.ToUTC) {
		window.partial = append(window.partial, latencyTimeRange{maxTime(lastFull, filter.FromUTC), filter.ToUTC})
	}
	return window
}

func nextBucketStart(start time.Time, location *time.Location) time.Time {
	low, high := start, start.Add(30*time.Minute)
	highStart := aggregate.BucketStart(high, location)
	for !highStart.After(start) {
		high = high.Add(30 * time.Minute)
		highStart = aggregate.BucketStart(high, location)
	}
	if highStart.Equal(high) {
		return high
	}
	for high.Sub(low) > time.Nanosecond {
		middle := low.Add(high.Sub(low) / 2)
		if aggregate.BucketStart(middle, location).After(start) {
			high = middle
		} else {
			low = middle.Add(time.Nanosecond)
		}
	}
	return aggregate.BucketStart(high, location)
}

func queryPartialDashboardRows(ctx context.Context, tx *sql.Tx, query partialDashboardQuery) ([]cachedRow, error) {
	window := aggregateFactWindow{query.window.start, query.window.end, query.sources}
	facts, err := queryAggregateFactsWindow(ctx, tx, window)
	if err != nil {
		return nil, err
	}
	filtered := facts[:0]
	for _, fact := range facts {
		if aggregateFactMatches(fact, query.filter) {
			filtered = append(filtered, fact)
		}
	}
	return cachedRowsFromFacts(filtered, query.location, query.version), nil
}

func aggregateFactMatches(item aggregateFact, filter usage.DashboardFilter) bool {
	if !containsOrEmpty(filter.Tools, item.fact.Source) || !containsOrEmpty(filter.Models, item.fact.Model) ||
		!containsOrEmpty(filter.Projects, item.fact.Project) || !containsOrEmpty(filter.Devices, item.device) ||
		!containsOrEmpty(filter.Terminals, item.fact.Terminal) || !matchesAnyOrEmpty(filter.ProvenanceSources, item.provenance) {
		return false
	}
	return len(filter.CaptureLevels) == 0 || captureContains(filter.CaptureLevels, item.captureLevel)
}

func cachedRowsFromFacts(items []aggregateFact, location *time.Location, version string) []cachedRow {
	rows := make([]cachedRow, 0)
	for dimensions, facts := range groupAggregateFacts(items) {
		values := cacheGroupValues(facts, location)
		for _, bucket := range aggregate.BuildBuckets(values.facts, aggregate.Options{Location: location, Version: version}) {
			key := timestamp(bucket.StartAt)
			metrics := cachedBucketMetrics{MetricsVersion: cachedBucketMetricsVersion, Bucket: bucket,
				Kpis: values.kpis[key], PriceCoverage: values.coverage[key], KnownCostMicroUSD: values.knownCosts[key],
				LatencyMillis: values.latencies[key]}
			metrics.Kpis.P95LatencyMillis = percentile95(append([]int64(nil), metrics.LatencyMillis...))
			rows = append(rows, cachedRow{source: dimensions.source, model: dimensions.model,
				project: dimensions.project, terminal: dimensions.terminal, metrics: metrics})
		}
	}
	return rows
}

func minTime(left, right time.Time) time.Time {
	if left.Before(right) {
		return left
	}
	return right
}

func maxTime(left, right time.Time) time.Time {
	if left.After(right) {
		return left
	}
	return right
}
