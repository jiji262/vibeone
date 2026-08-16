package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"cursor/internal/usage"
)

// GetDashboard returns exact fact counts and timezone-aware derived buckets.
func (store *Store) GetDashboard(ctx context.Context, filter usage.DashboardFilter, options QueryOptions) (usage.Dashboard, error) {
	if err := normalizeQueryFilter(&filter); err != nil {
		return usage.Dashboard{}, err
	}
	version := resolveVersion(options.AggregationVersion)
	if err := store.ensureBucketCache(ctx, filter.Timezone, version); err != nil {
		return usage.Dashboard{}, err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return usage.Dashboard{}, err
	}
	defer tx.Rollback()
	location, _ := time.LoadLocation(filter.Timezone)
	rows, err := readDashboardRows(ctx, tx, dashboardRowsQuery{filter, version, location})
	if err != nil {
		return usage.Dashboard{}, err
	}
	// 快速通道:完整管线尚未消化的文件先以轻解析计数顶数,让首扫几分钟内出数;
	// checkpoint 落地一个文件,它的 quick 行即让位,数字逐文件从估计收敛为台账。
	quick, err := quickTallyRows(ctx, tx, filter, location, version)
	if err != nil {
		return usage.Dashboard{}, err
	}
	rows = append(rows, quick...)
	// KPI totals 从桶缓存行内存聚合,与 rankings 同源同口径。此前 totals 直接对
	// 41 万行事实表跑 4 条聚合 SQL:首扫完成后单条 attempt totals 实测 20.8s
	// (5.9G 库冷页随机读),15s 查询预算直接爆,整页 context deadline exceeded。
	// 桶缓存行只有数千,毫秒级。pricingMode=current(重定价)仍走事实表原路。
	totals := totalsFromCachedRows(rows)
	buckets := collapseCachedBuckets(rows)
	rankings := rankingsFromCachedRows(rows)
	latencies := groupCachedLatencies(rows, location)
	cost, coverage, err := dashboardPricing(ctx, tx, filter, options.PriceProjector, location, buckets, rankings, rows)
	if err != nil {
		return usage.Dashboard{}, err
	}
	health, err := healthFrom(ctx, tx)
	if err != nil {
		return usage.Dashboard{}, err
	}
	if err := tx.Commit(); err != nil {
		return usage.Dashboard{}, err
	}
	return usage.Dashboard{Filter: filter, Kpis: dashboardKPIs(totals, cost), Totals: totals,
		EstimatedCostMicroUSD: cost, PriceCoverage: coverage, ThirtyMinuteBuckets: buckets,
		DailyBuckets: dailyBuckets(buckets, location, latencies.daily),
		Heatmap:      heatmapCells(buckets, location, latencies.hour),
		Rankings:     rankings, Health: health, GeneratedAt: nowUTC()}, nil
}

func dashboardKPIs(totals usage.DashboardKPIs, cost *int64) []usage.KPI {
	costValue := float64(0)
	if cost != nil {
		costValue = float64(*cost)
	}
	items := []usage.KPI{{Key: "estimated_cost_micro_usd", Value: costValue, Known: cost != nil}}
	items = append(items, tokenKPIs(totals.TokenUsage)...)
	return append(items, countKPIs(totals)...)
}

// tokenKPIs splits the total into the input/output/cache cards the overview
// shows next to it. Cache is counted inside input because every cached part is
// an input component; tokens stays the mutually exclusive sum.
func tokenKPIs(tokens usage.TokenUsage) []usage.KPI {
	cache := sumTokenParts(tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown)
	input := saturatingAdd(sumTokenParts(tokens.InputNonCached), cache)
	output := sumTokenParts(tokens.OutputNonReasoning, tokens.OutputReasoning)
	return []usage.KPI{
		{Key: "tokens", Value: float64(tokenTotal(tokens)), Known: true},
		{Key: "input_tokens", Value: float64(input), Known: true},
		{Key: "output_tokens", Value: float64(output), Known: true},
		{Key: "cache_tokens", Value: float64(cache), Known: true},
	}
}

func countKPIs(totals usage.DashboardKPIs) []usage.KPI {
	return []usage.KPI{
		{Key: "active_seconds", Value: float64(totals.ActiveSeconds), Known: true},
		{Key: "total_seconds", Value: float64(totals.TotalSeconds), Known: true},
		{Key: "sessions", Value: float64(totals.Sessions), Known: true},
		{Key: "total_messages", Value: float64(totals.TotalMessages), Known: true},
		{Key: "user_messages", Value: float64(totals.UserMessages), Known: true},
		{Key: "requests", Value: float64(totals.Requests), Known: true},
		{Key: "attempts", Value: float64(totals.Attempts), Known: true},
		{Key: "errors", Value: float64(totals.Errors), Known: true},
		{Key: "retries", Value: float64(totals.Retries), Known: true},
		{Key: "p95_latency_millis", Value: float64(totals.P95LatencyMillis), Known: true},
	}
}

func sumTokenParts(parts ...*int64) int64 {
	var total int64
	for _, value := range parts {
		if value != nil && *value > 0 {
			total = saturatingAdd(total, *value)
		}
	}
	return total
}

func dailyBuckets(items []usage.UsageBucket, location *time.Location,
	latencies map[string][]int64) []usage.UsageBucket {
	grouped := make(map[string]usage.UsageBucket)
	for _, item := range items {
		local := item.StartAt.In(location)
		key := local.Format("2006-01-02")
		existing := grouped[key]
		if existing.Timezone == "" {
			start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
			existing = usage.UsageBucket{StartAt: start.UTC(), EndAt: start.AddDate(0, 0, 1).UTC(),
				Timezone: item.Timezone, AggregationVersion: item.AggregationVersion}
			if item.EstimatedCostMicroUSD != nil {
				existing.EstimatedCostMicroUSD = usage.Int64(0)
			}
		}
		mergeUsageBucket(&existing, item)
		grouped[key] = existing
	}
	keys := make([]string, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]usage.UsageBucket, 0, len(keys))
	for _, key := range keys {
		item := grouped[key]
		item.Kpis.P95LatencyMillis = percentile95(latencies[key])
		result = append(result, item)
	}
	return result
}

func mergeUsageBucket(total *usage.UsageBucket, item usage.UsageBucket) {
	mergeTokenUsage(&total.Kpis.TokenUsage, item.Kpis.TokenUsage)
	mergeDashboardKPIs(&total.Kpis, item.Kpis)
	totalHadAttempts := total.PriceCoverage.TotalAttempts > 0
	mergePriceCoverage(&total.PriceCoverage, item.PriceCoverage)
	if item.PriceCoverage.TotalAttempts == 0 {
		return
	}
	if !totalHadAttempts {
		total.EstimatedCostMicroUSD = cloneInt64(item.EstimatedCostMicroUSD)
		return
	}
	if total.EstimatedCostMicroUSD == nil || item.EstimatedCostMicroUSD == nil {
		total.EstimatedCostMicroUSD = nil
		return
	}
	value := saturatingAdd(*total.EstimatedCostMicroUSD, *item.EstimatedCostMicroUSD)
	total.EstimatedCostMicroUSD = usage.Int64(value)
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	return usage.Int64(*value)
}

func heatmapCells(items []usage.UsageBucket, location *time.Location,
	latencies map[string][]int64) []usage.HeatmapCell {
	grouped := make(map[string]usage.UsageBucket)
	for _, item := range items {
		local := item.StartAt.In(location)
		_, offset := local.Zone()
		key := local.Format("2006-01-02T15") + fmt.Sprint("/", offset)
		value := grouped[key]
		if value.Timezone == "" {
			value = item
		} else {
			value.EndAt = item.EndAt
			mergeUsageBucket(&value, item)
		}
		grouped[key] = value
	}
	result := make([]usage.HeatmapCell, 0, len(grouped))
	for _, item := range grouped {
		local := item.StartAt.In(location)
		_, offset := local.Zone()
		key := local.Format("2006-01-02T15") + fmt.Sprint("/", offset)
		item.Kpis.P95LatencyMillis = percentile95(latencies[key])
		result = append(result, usage.HeatmapCell{StartAt: item.StartAt, EndAt: item.EndAt,
			Timezone: item.Timezone, AggregationVersion: item.AggregationVersion,
			Hour: item.StartAt.In(location).Hour(), Kpis: item.Kpis,
			EstimatedCostMicroUSD: item.EstimatedCostMicroUSD, PriceCoverage: item.PriceCoverage})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].StartAt.Before(result[j].StartAt) })
	return result
}

func percentile95(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	index := (95*len(values)+99)/100 - 1
	return values[index]
}
