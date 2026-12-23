package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"cursor/internal/usage"
)

// GetAnnualSummary 汇总一个本地年份的用量,供年度回顾使用。它与「详细记录」读同一批桶缓存行,
// 差别有两处:旧 usage.json 导入的 Cursor 行不算(前端直接读 usage.json 合并,两边都算会重复);
// 返回值不含项目、终端与设备。快速统计行本来就不在桶缓存里。查询路径不碰 usageMutationMu。
func (store *Store) GetAnnualSummary(ctx context.Context, query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	filter, err := query.Filter()
	if err != nil {
		return usage.AnnualSummary{}, err
	}
	version := resolveVersion("")
	if err := store.ensureBucketCache(ctx, filter.Timezone, version); err != nil {
		return usage.AnnualSummary{}, err
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return usage.AnnualSummary{}, err
	}
	defer tx.Rollback()
	rows, location, err := readRegisteredRows(ctx, tx, filter, version)
	if err != nil {
		return usage.AnnualSummary{}, err
	}
	imported, err := importedHistorySources(ctx, tx)
	if err != nil {
		return usage.AnnualSummary{}, err
	}
	builder := newAnnualBuilder(query, location)
	for _, row := range rows {
		if !imported[row.source] {
			builder.add(row)
		}
	}
	summary := builder.build()
	summary.FirstYear, summary.LastYear, err = recordedYears(ctx, tx, location)
	return summary, err
}

// importedHistorySources 返回按天导入的旧历史用过的来源名。名字随应用改名变过,所以查表而不写死。
func importedHistorySources(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT source_tool FROM legacy_usage_daily`)
	if err != nil {
		return nil, fmt.Errorf("query imported usage sources: %w", err)
	}
	defer rows.Close()
	sources := make(map[string]bool)
	for rows.Next() {
		var source string
		if err := rows.Scan(&source); err != nil {
			return nil, err
		}
		sources[source] = true
	}
	return sources, rows.Err()
}

// recordedYears 返回最早、最近一次调用所在的本地年份,没有调用时都是 0。
// 两个子查询各走一次主键(started_at 在最前),不随调用数变慢。
func recordedYears(ctx context.Context, tx *sql.Tx, location *time.Location) (first, last int, err error) {
	var from, to sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT (SELECT MIN(started_at) FROM calls),(SELECT MAX(started_at) FROM calls)`).Scan(&from, &to)
	if err != nil {
		return 0, 0, fmt.Errorf("query recorded usage years: %w", err)
	}
	if !from.Valid || !to.Valid {
		return 0, 0, nil
	}
	return timeFromMicros(from.Int64).In(location).Year(), timeFromMicros(to.Int64).In(location).Year(), nil
}

type annualBuilder struct {
	summary  usage.AnnualSummary
	location *time.Location
	days     map[string]*usage.AnnualDay
	models   map[string]*usage.AnnualGroup
	tools    map[string]*usage.AnnualGroup
}

func newAnnualBuilder(query usage.AnnualSummaryQuery, location *time.Location) *annualBuilder {
	hours := make([][]int64, usage.AnnualWeekdays)
	for index := range hours {
		hours[index] = make([]int64, usage.AnnualHours)
	}
	return &annualBuilder{
		summary:  usage.AnnualSummary{Year: query.Year, Timezone: query.Timezone, WeekdayHours: hours},
		location: location, days: make(map[string]*usage.AnnualDay),
		models: make(map[string]*usage.AnnualGroup), tools: make(map[string]*usage.AnnualGroup),
	}
}

// add 跳过零用量行:遥测空壳也会落成事实,算进来会凭空多出一天、一个工具(同 recordHasUsage)。
func (builder *annualBuilder) add(row cachedRow) {
	item := annualItemOf(row.metrics)
	if item.total == 0 && item.cost.KnownMicroUSD == 0 {
		return
	}
	local := row.metrics.Bucket.StartAt.In(builder.location)
	item.date, item.month = local.Format(time.DateOnly), int(local.Month())-1
	day := builder.days[item.date]
	if day == nil {
		day = &usage.AnnualDay{Date: item.date}
		builder.days[item.date] = day
	}
	day.Calls = saturatingAdd(day.Calls, item.calls)
	addAnnualTokens(&day.Tokens, item.tokens)
	addAnnualCost(&day.Cost, item.cost)
	hour := &builder.summary.WeekdayHours[mondayFirst(local.Weekday())][local.Hour()]
	*hour = saturatingAdd(*hour, item.total)
	addAnnualGroup(builder.models, row.model, item)
	addAnnualGroup(builder.tools, row.source, item)
}

func (builder *annualBuilder) build() usage.AnnualSummary {
	summary := builder.summary
	summary.Days = make([]usage.AnnualDay, 0, len(builder.days))
	for _, day := range builder.days {
		summary.Days = append(summary.Days, *day)
	}
	sort.Slice(summary.Days, func(i, j int) bool { return summary.Days[i].Date < summary.Days[j].Date })
	summary.Models, summary.Tools = sortedAnnualGroups(builder.models), sortedAnnualGroups(builder.tools)
	return summary
}

// annualItem 是一行桶缓存折算出的年度分量。
type annualItem struct {
	date         string
	month        int
	calls, total int64
	tokens       usage.AnnualTokens
	cost         usage.AnnualCost
}

func annualItemOf(metrics cachedBucketMetrics) annualItem {
	parts, coverage := usageTokens(metrics.Bucket.TokenUsage), metrics.PriceCoverage
	return annualItem{
		calls: metrics.Kpis.Requests, total: tokenTotal(parts),
		tokens: usage.AnnualTokens{
			Input: sumTokenParts(parts.InputNonCached), CacheRead: sumTokenParts(parts.InputCacheRead),
			CacheWrite: sumTokenParts(parts.InputCacheWrite, parts.InputCacheWrite5m,
				parts.InputCacheWrite1h, parts.InputCacheWriteUnknown),
			Output: sumTokenParts(parts.OutputNonReasoning, parts.OutputReasoning),
		},
		cost: usage.AnnualCost{
			KnownMicroUSD: knownCostForCachedMetrics(metrics), ApproximateMicroUSD: coverage.ApproximateCostMicroUSD,
			PricedCalls: coverage.PricedAttempts, TotalCalls: coverage.TotalAttempts,
		},
	}
}

func addAnnualTokens(total *usage.AnnualTokens, item usage.AnnualTokens) {
	total.Input = saturatingAdd(total.Input, item.Input)
	total.CacheRead = saturatingAdd(total.CacheRead, item.CacheRead)
	total.CacheWrite = saturatingAdd(total.CacheWrite, item.CacheWrite)
	total.Output = saturatingAdd(total.Output, item.Output)
}

func addAnnualCost(total *usage.AnnualCost, item usage.AnnualCost) {
	total.KnownMicroUSD = saturatingAdd(total.KnownMicroUSD, item.KnownMicroUSD)
	total.ApproximateMicroUSD = saturatingAdd(total.ApproximateMicroUSD, item.ApproximateMicroUSD)
	total.PricedCalls = saturatingAdd(total.PricedCalls, item.PricedCalls)
	total.TotalCalls = saturatingAdd(total.TotalCalls, item.TotalCalls)
}

func addAnnualGroup(groups map[string]*usage.AnnualGroup, key string, item annualItem) {
	group := groups[key]
	if group == nil {
		group = &usage.AnnualGroup{Key: key, MonthlyTokens: make([]int64, usage.AnnualMonths)}
		groups[key] = group
	}
	addAnnualTokens(&group.Tokens, item.tokens)
	addAnnualCost(&group.Cost, item.cost)
	group.MonthlyTokens[item.month] = saturatingAdd(group.MonthlyTokens[item.month], item.total)
}

func sortedAnnualGroups(groups map[string]*usage.AnnualGroup) []usage.AnnualGroup {
	items := make([]usage.AnnualGroup, 0, len(groups))
	for _, group := range groups {
		items = append(items, *group)
	}
	total := func(tokens usage.AnnualTokens) int64 {
		return saturatingAdd(saturatingAdd(tokens.Input, tokens.CacheRead), saturatingAdd(tokens.CacheWrite, tokens.Output))
	}
	sort.Slice(items, func(i, j int) bool {
		left, right := total(items[i].Tokens), total(items[j].Tokens)
		if left != right {
			return left > right
		}
		return items[i].Key < items[j].Key
	})
	return items
}

// mondayFirst 把 time.Weekday(周日为 0)换成周一为 0。
func mondayFirst(day time.Weekday) int {
	return (int(day) + usage.AnnualWeekdays - 1) % usage.AnnualWeekdays
}
