package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

type projectedCostValue struct {
	known    int64
	coverage usage.PriceCoverage
}

type dashboardCost struct {
	complete *int64
	known    int64
	coverage usage.PriceCoverage
}

func summarizeDashboardCost(known int64, coverage usage.PriceCoverage) dashboardCost {
	result := dashboardCost{known: known, coverage: coverage}
	if coverage.TotalAttempts > 0 && coverage.PricedAttempts == coverage.TotalAttempts {
		result.complete = usage.Int64(known)
	}
	return result
}

type currentPricing struct {
	total    projectedCostValue
	buckets  map[int64]projectedCostValue
	rankings map[rankingKey]projectedCostValue
}

type projectedAttempt struct {
	attempt                 usage.NetworkAttempt
	requestAt               time.Time
	tool, model, projectKey string
}

func dashboardPricing(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter,
	projector PriceProjector, location *time.Location, buckets []usage.UsageBucket,
	rankings []usage.Ranking, rankingSourceRows []cachedRow) (dashboardCost, error) {
	if filter.PricingMode != usage.PricingModeCurrent {
		// 快照价(默认)从桶缓存聚合,不碰事实表——那条全表聚合在首扫完成后的
		// 5.9G 库上同样是十秒级。current(当前官方价)必须逐 attempt 重定价,
		// 保留事实表路径,显式切换才走。
		return snapshotCostFromCachedRows(rankingSourceRows), nil
	}
	current, err := prepareCurrentProjector(ctx, filter.PricingMode, projector)
	if err != nil {
		return dashboardCost{}, err
	}
	pricing, err := queryCurrentPricing(ctx, tx, filter, current, location)
	if err != nil {
		return dashboardCost{}, err
	}
	pricing.applyBuckets(buckets)
	pricing.applyRankings(rankings)
	return summarizeDashboardCost(pricing.total.known, pricing.total.coverage), nil
}

func queryCurrentPricing(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter,
	projector PriceProjector, location *time.Location) (currentPricing, error) {
	result := currentPricing{buckets: make(map[int64]projectedCostValue),
		rankings: make(map[rankingKey]projectedCostValue)}
	where := requestFilter(filter)
	query := "SELECT " + attemptColumns + `,r.started_at,r.source_tool,r.model,COALESCE(s.project,'')
		FROM network_attempts a JOIN logical_requests r ON r.id=a.request_id
		LEFT JOIN sessions s ON s.session_row=r.session_row WHERE ` + where.clause + ` ORDER BY a.started_at,a.id`
	rows, err := tx.QueryContext(ctx, query, where.args...)
	if err != nil {
		return result, fmt.Errorf("query current usage pricing: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanProjectedAttempt(rows)
		if err != nil {
			return result, err
		}
		if err := result.addAttempt(ctx, item, projector, location); err != nil {
			return result, err
		}
	}
	return result, rows.Err()
}

func scanProjectedAttempt(scanner rowScanner) (projectedAttempt, error) {
	var item projectedAttempt
	var at int64
	attempt, err := scanAttemptFrom(scanner, []any{&at, &item.tool, &item.model, &item.projectKey})
	item.attempt, item.requestAt = attempt, timeFromMicros(at)
	return item, err
}

func (pricing *currentPricing) addAttempt(ctx context.Context, item projectedAttempt,
	projector PriceProjector, location *time.Location) error {
	cost, covered, err := projectAttempt(ctx, item.attempt, usage.PricingModeCurrent, projector)
	if err != nil {
		return err
	}
	pricing.total.add(item.attempt, cost, covered)
	start := timestamp(aggregate.BucketStart(item.requestAt, location))
	value := pricing.buckets[start]
	value.add(item.attempt, cost, covered)
	pricing.buckets[start] = value
	for _, key := range []rankingKey{{"tool", item.tool}, {"model", item.model}, {"project", item.projectKey}} {
		value := pricing.rankings[key]
		value.add(item.attempt, cost, covered)
		pricing.rankings[key] = value
	}
	return nil
}

func (value *projectedCostValue) add(attempt usage.NetworkAttempt, cost *int64, covered bool) {
	tokens := tokenTotal(attempt.TokenUsage)
	value.coverage.TotalAttempts++
	value.coverage.TotalTokens = saturatingAdd(value.coverage.TotalTokens, tokens)
	if !covered || cost == nil || *cost < 0 {
		return
	}
	value.coverage.PricedAttempts++
	value.coverage.PricedTokens = saturatingAdd(value.coverage.PricedTokens, tokens)
	value.known = saturatingAdd(value.known, *cost)
}

func (value projectedCostValue) cost() *int64 {
	if value.coverage.TotalAttempts == 0 || value.coverage.PricedAttempts != value.coverage.TotalAttempts {
		return nil
	}
	return usage.Int64(value.known)
}

func (pricing currentPricing) applyBuckets(items []usage.UsageBucket) {
	for index := range items {
		value := pricing.buckets[timestamp(items[index].StartAt)]
		items[index].PriceCoverage = value.coverage
		items[index].EstimatedCostMicroUSD = value.cost()
	}
}

func (pricing currentPricing) applyRankings(items []usage.Ranking) {
	for index := range items {
		value := pricing.rankings[rankingKey{items[index].Dimension, items[index].Key}]
		items[index].PriceCoverage = value.coverage
		items[index].EstimatedCostMicroUSD = value.cost()
	}
}
