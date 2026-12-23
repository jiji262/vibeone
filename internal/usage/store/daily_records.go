package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"time"

	"cursor/internal/usage"
)

const maxDailyRecordsPage = 200

// ListDailyRecords 服务用量页的「详细记录」表:按本地日×(工具,模型,项目,终端)
// 聚合 bucket 缓存行,日期倒序、同日按 token 总量倒序,偏移游标分页并返回精确总数。
// 数据与 dashboard 同一口径(同一批缓存行);费用沿用 rankings 的保守规则——
// 该组合当日尝试未全部定价就给 nil,不给部分数字。查询路径不碰 usageMutationMu。
func (store *Store) ListDailyRecords(ctx context.Context, query usage.ListDailyRecordsQuery) (usage.ListDailyRecordsResult, error) {
	filter := query.Filter
	if err := normalizeQueryFilter(&filter); err != nil {
		return usage.ListDailyRecordsResult{}, err
	}
	version := resolveVersion(query.AggregationVersion)
	if err := store.ensureBucketCache(ctx, filter.Timezone, version); err != nil {
		return usage.ListDailyRecordsResult{}, err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return usage.ListDailyRecordsResult{}, err
	}
	defer tx.Rollback()
	records, err := readDailyRecordSnapshot(ctx, tx, filter, version)
	if err != nil {
		return usage.ListDailyRecordsResult{}, err
	}
	return pageDailyRecords(records, query.Cursor, query.Limit)
}

func readDailyRecordSnapshot(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter, version string) ([]usage.DailyUsageRecord, error) {
	rows, location, err := readRegisteredRows(ctx, tx, filter, version)
	if err != nil {
		return nil, err
	}
	return collapseDailyRecords(rows, location), nil
}

// readRegisteredRows 在同一读快照内确认缓存覆盖后读桶缓存行，避免预热后并发失效被解释成零用量。
func readRegisteredRows(ctx context.Context, tx *sql.Tx, filter usage.DashboardFilter, version string) ([]cachedRow, *time.Location, error) {
	var registered bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bucket_cache_timezones WHERE timezone=? AND aggregation_version=?)`, filter.Timezone, version).Scan(&registered); err != nil {
		return nil, nil, err
	}
	if !registered {
		return nil, nil, fmt.Errorf("usage daily bucket cache changed during query")
	}
	rows, err := readCachedRows(ctx, tx, filter, version)
	if err != nil {
		return nil, nil, err
	}
	location, err := time.LoadLocation(filter.Timezone)
	return rows, location, err
}

type dailyRecordKey struct {
	date, source, model, project, terminal string
}

type dailyRecordTotals struct {
	record   usage.DailyUsageRecord
	covered  bool
	attempts int64
}

func collapseDailyRecords(rows []cachedRow, location *time.Location) []usage.DailyUsageRecord {
	grouped := make(map[dailyRecordKey]*dailyRecordTotals)
	for _, row := range rows {
		bucket := row.metrics.Bucket
		key := dailyRecordKey{
			date:   bucket.StartAt.In(location).Format("2006-01-02"),
			source: row.source, model: row.model, project: row.project, terminal: row.terminal,
		}
		item := grouped[key]
		if item == nil {
			item = &dailyRecordTotals{record: usage.DailyUsageRecord{Date: key.date,
				SourceTool: key.source, Model: key.model, Project: key.project, Terminal: key.terminal},
				covered: true}
			grouped[key] = item
		}
		tokens := usageTokens(bucket.TokenUsage)
		item.record.InputTokens = saturatingAdd(item.record.InputTokens, sumTokenParts(tokens.InputNonCached))
		item.record.OutputTokens = saturatingAdd(item.record.OutputTokens,
			sumTokenParts(tokens.OutputNonReasoning, tokens.OutputReasoning))
		item.record.CacheTokens = saturatingAdd(item.record.CacheTokens, sumTokenParts(tokens.InputCacheRead,
			tokens.InputCacheWrite, tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown))
		coverage := row.metrics.PriceCoverage
		item.attempts += coverage.TotalAttempts
		if coverage.PricedAttempts != coverage.TotalAttempts {
			item.covered = false
		}
		cost := snapshotCostForCachedMetrics(row.metrics)
		if cost != nil {
			if item.record.EstimatedCostMicroUSD == nil {
				item.record.EstimatedCostMicroUSD = usage.Int64(0)
			}
			*item.record.EstimatedCostMicroUSD = saturatingAdd(*item.record.EstimatedCostMicroUSD, *cost)
		}
	}
	records := make([]usage.DailyUsageRecord, 0, len(grouped))
	for _, item := range grouped {
		if !item.covered || item.attempts == 0 {
			item.record.EstimatedCostMicroUSD = nil
		}
		if !recordHasUsage(item.record) {
			continue
		}
		records = append(records, item.record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Date != records[j].Date {
			return records[i].Date > records[j].Date
		}
		left := records[i].InputTokens + records[i].OutputTokens + records[i].CacheTokens
		right := records[j].InputTokens + records[j].OutputTokens + records[j].CacheTokens
		if left != right {
			return left > right
		}
		return dailyRecordOrderKey(records[i]) < dailyRecordOrderKey(records[j])
	})
	return records
}

// recordHasUsage 挡住零用量行。OTel 遥测通道推来的 user_prompt / tool_decision
// 等事件带 session/request id 却不带 token,采集层为了让事件有父级必须把它们
// 物化成事实(realtime 的最小相关性契约),结果「详细记录」里出现一行工具叫
// otel、模型与项目皆空、数字全零的噪音。用量表按定义只列有用量的行——这条
// 判据与来源无关,任何通道产出的空壳都同样挡掉。
func recordHasUsage(record usage.DailyUsageRecord) bool {
	if record.InputTokens > 0 || record.OutputTokens > 0 || record.CacheTokens > 0 {
		return true
	}
	return record.EstimatedCostMicroUSD != nil && *record.EstimatedCostMicroUSD > 0
}

func dailyRecordOrderKey(record usage.DailyUsageRecord) string {
	return record.SourceTool + "\x00" + record.Model + "\x00" + record.Project + "\x00" + record.Terminal
}

func pageDailyRecords(records []usage.DailyUsageRecord, cursor string, limit int) (usage.ListDailyRecordsResult, error) {
	if limit <= 0 || limit > maxDailyRecordsPage {
		limit = maxDailyRecordsPage
	}
	offset := 0
	if cursor != "" {
		parsed, err := strconv.Atoi(cursor)
		if err != nil || parsed < 0 {
			return usage.ListDailyRecordsResult{}, fmt.Errorf("invalid usage records cursor")
		}
		offset = parsed
	}
	result := usage.ListDailyRecordsResult{Total: len(records), Items: []usage.DailyUsageRecord{}}
	if offset >= len(records) {
		return result, nil
	}
	end := min(offset+limit, len(records))
	result.Items = records[offset:end]
	if end < len(records) {
		result.NextCursor = strconv.Itoa(end)
	}
	return result, nil
}
