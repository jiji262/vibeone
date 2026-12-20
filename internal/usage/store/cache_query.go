package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"cursor/internal/usage"
)

type sqlQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type cachedRow struct {
	source, model, project, terminal string
	metrics                          cachedBucketMetrics
}

func readCachedRows(ctx context.Context, db sqlQueryer, filter usage.DashboardFilter, version string) ([]cachedRow, error) {
	parts := []string{"b.timezone=?", "b.aggregation_version=?", "b.bucket_start_utc>=?", "b.bucket_start_utc<?"}
	args := []any{filter.Timezone, version, timestamp(filter.FromUTC), timestamp(filter.ToUTC)}
	parts, args = appendSharedFilters(parts, args, filter, factColumns{source: "b.source_tool",
		model: "b.model", project: "b.project", device: "b.device_id",
		terminal: "b.terminal_id", capture: "b.capture_level"})
	parts, args = appendJSONListFilter(parts, args, "b.provenance_sources_json", filter.ProvenanceSources)
	query := `SELECT b.source_tool,b.model,b.project,b.terminal_id,b.metrics FROM usage_buckets b WHERE ` +
		strings.Join(parts, " AND ") + ` ORDER BY b.bucket_start_utc,b.dim`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query cached usage buckets: %w", err)
	}
	defer rows.Close()
	items := make([]cachedRow, 0)
	for rows.Next() {
		var item cachedRow
		var packed []byte
		if err := rows.Scan(&item.source, &item.model, &item.project, &item.terminal, &packed); err != nil {
			return nil, err
		}
		metrics, err := unpackText(packed)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(metrics), &item.metrics); err != nil {
			return nil, fmt.Errorf("decode cached usage bucket: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func collapseCachedBuckets(rows []cachedRow) []usage.UsageBucket {
	grouped := make(map[int64]usage.UsageBucket)
	costKnown := make(map[int64]bool)
	latencies := make(map[int64][]int64)
	for _, row := range rows {
		bucket := row.metrics.Bucket
		key := timestamp(bucket.StartAt)
		item := grouped[key]
		if item.Timezone == "" {
			item = usage.UsageBucket{StartAt: bucket.StartAt, EndAt: bucketEnd(bucket),
				Timezone: bucket.Timezone, AggregationVersion: bucket.Version,
				EstimatedCostMicroUSD: usage.Int64(0)}
			costKnown[key] = true
		}
		mergeTokenUsage(&item.Kpis.TokenUsage, usageTokens(bucket.TokenUsage))
		mergeDashboardKPIs(&item.Kpis, row.metrics.Kpis)
		latencies[key] = append(latencies[key], row.metrics.LatencyMillis...)
		mergePriceCoverage(&item.PriceCoverage, row.metrics.PriceCoverage)
		if row.metrics.PriceCoverage.TotalAttempts > 0 {
			rowCost := snapshotCostForCachedMetrics(row.metrics)
			if rowCost == nil {
				costKnown[key] = false
			} else if costKnown[key] {
				*item.EstimatedCostMicroUSD = saturatingAdd(*item.EstimatedCostMicroUSD, *rowCost)
			}
		}
		grouped[key] = item
	}
	keys := sortedBucketStarts(grouped)
	result := make([]usage.UsageBucket, 0, len(keys))
	for _, key := range keys {
		item := grouped[key]
		if item.PriceCoverage.TotalAttempts == 0 || !costKnown[key] {
			item.EstimatedCostMicroUSD = nil
		}
		item.Kpis.P95LatencyMillis = percentile95(latencies[key])
		result = append(result, item)
	}
	return result
}

func rankingsFromCachedRows(rows []cachedRow) []usage.Ranking {
	grouped := make(map[rankingKey]usage.Ranking)
	latencies := make(map[rankingKey][]int64)
	for _, row := range rows {
		for _, value := range []struct{ dimension, key string }{{"tool", row.source}, {"model", row.model},
			{"project", row.project}, {"terminal", row.terminal}} {
			mergeCachedRanking(grouped, value.dimension, value.key, row.metrics)
			index := rankingKey{value.dimension, value.key}
			latencies[index] = append(latencies[index], row.metrics.LatencyMillis...)
		}
	}
	items := make([]usage.Ranking, 0, len(grouped))
	for _, item := range grouped {
		item.Kpis.P95LatencyMillis = percentile95(latencies[rankingKey{item.Dimension, item.Key}])
		if item.PriceCoverage.TotalAttempts == 0 || item.PriceCoverage.PricedAttempts != item.PriceCoverage.TotalAttempts {
			item.EstimatedCostMicroUSD = nil
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return tokenTotal(items[i].Kpis.TokenUsage) > tokenTotal(items[j].Kpis.TokenUsage)
	})
	return items
}

func mergeCachedRanking(grouped map[rankingKey]usage.Ranking, dimension, key string, metrics cachedBucketMetrics) {
	if key == "" {
		return
	}
	index := rankingKey{dimension, key}
	item := grouped[index]
	item.Dimension, item.Key = dimension, key
	mergeTokenUsage(&item.Kpis.TokenUsage, usageTokens(metrics.Bucket.TokenUsage))
	mergeDashboardKPIs(&item.Kpis, metrics.Kpis)
	mergePriceCoverage(&item.PriceCoverage, metrics.PriceCoverage)
	if item.EstimatedCostMicroUSD == nil {
		item.EstimatedCostMicroUSD = usage.Int64(0)
	}
	if cost := snapshotCostForCachedMetrics(metrics); cost != nil {
		*item.EstimatedCostMicroUSD = saturatingAdd(*item.EstimatedCostMicroUSD, *cost)
	}
	grouped[index] = item
}

// totalsFromCachedRows 把 dashboard 顶部 KPI 从桶缓存行聚合出来:与 rankings
// 完全同源同口径。避免对事实表的全量聚合——那在首扫完成后的 5.9G 库上会超时。
func totalsFromCachedRows(rows []cachedRow) usage.DashboardKPIs {
	var totals usage.DashboardKPIs
	latencies := make([]int64, 0)
	for _, row := range rows {
		mergeDashboardKPIs(&totals, row.metrics.Kpis)
		mergeTokenUsage(&totals.TokenUsage, usageTokens(row.metrics.Bucket.TokenUsage))
		mergeTokenUsage(&totals.TokenUsage, row.metrics.Kpis.TokenUsage)
		latencies = append(latencies, row.metrics.LatencyMillis...)
	}
	totals.P95LatencyMillis = percentile95(latencies)
	return totals
}

// Session facts share bucket dimensions with their requests so KPI aggregation can
// count activity once. They do not represent billable attempts, but their unknown
// aggregate cost makes Bucket.CostMicroUSD nil. Attempt coverage is authoritative:
// when every attempt is priced, KnownCostMicroUSD is the complete snapshot cost.
func knownCostForCachedMetrics(metrics cachedBucketMetrics) int64 {
	if metrics.MetricsVersion >= knownCostFieldMetricsVersion {
		return metrics.KnownCostMicroUSD
	}
	// v2 stored the same subtotal on aggregate.Bucket. Keep old caches readable;
	// the next ingest or targeted bucket rebuild upgrades them to the explicit field.
	return metrics.Bucket.KnownCostMicroUSD
}

func snapshotCostForCachedMetrics(metrics cachedBucketMetrics) *int64 {
	coverage := metrics.PriceCoverage
	if coverage.TotalAttempts == 0 || coverage.PricedAttempts != coverage.TotalAttempts {
		return nil
	}
	return usage.Int64(knownCostForCachedMetrics(metrics))
}

// snapshotCostFromCachedRows preserves both pricing views without querying facts:
// complete remains nil when any billable attempt is unpriced, while known is the
// exact subtotal the UI can disclose as a lower bound instead of hiding all cost.
func snapshotCostFromCachedRows(rows []cachedRow) dashboardCost {
	var coverage usage.PriceCoverage
	var known int64
	for _, row := range rows {
		mergePriceCoverage(&coverage, row.metrics.PriceCoverage)
		known = saturatingAdd(known, knownCostForCachedMetrics(row.metrics))
	}
	return summarizeDashboardCost(known, coverage)
}
