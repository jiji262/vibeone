package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

type aggregateFact struct {
	fact              aggregate.Fact
	kpis              usage.DashboardKPIs
	device            string
	captureLevel      usage.CaptureLevel
	request           bool
	requestID         string
	provenance        []string
	priceCoverage     usage.PriceCoverage
	knownCostMicroUSD int64
	legacyCalls       int64
	latencyMillis     []int64
}

type aggregateDimensions struct {
	source, model, project, device, terminal, capture, provenance string
}

type cachedBucketMetrics struct {
	MetricsVersion    int                 `json:"metricsVersion"`
	Bucket            aggregate.Bucket    `json:"bucket"`
	Kpis              usage.DashboardKPIs `json:"kpis"`
	PriceCoverage     usage.PriceCoverage `json:"priceCoverage"`
	KnownCostMicroUSD int64               `json:"knownCostMicroUsd"`
	LatencyMillis     []int64             `json:"latencyMillis,omitempty"`
}

// bucketCacheBuildTimeout 是首次全量建桶的独立预算。真机 41 万事实行实测
// 30~40 秒;留足余量,但仍是有界的,不至于让一次坏查询挂死写锁。
const bucketCacheBuildTimeout = 5 * time.Minute

func (store *Store) ensureBucketCache(ctx context.Context, timezone, version string) error {
	// 快路径：时区注册后（首查之后永远命中）不抢 mutation 锁。扫描期间 ingest
	// 几乎连续持锁,这里若排队,每个 dashboard 查询都会等到 15s 超时;WAL 读者
	// 本就不被写者阻塞,已注册时区的查询无需任何互斥。
	var registered int
	err := store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bucket_cache_timezones
		WHERE timezone=? AND aggregation_version=?)`, timezone, version).Scan(&registered)
	if err == nil && registered == 1 {
		return nil
	}
	// 传进来就已经死掉的 context 一律不动手:这是全仓 mutation 的既有契约
	// (已取消的调用不得留下任何行),剥离 deadline 不能顺带把它也绕过去。
	if err := ctx.Err(); err != nil {
		return err
	}
	// 首次构建是 O(全库):真机 41 万事实行要 30~40 秒,而调用方(dashboard 查询)
	// 只有 15 秒预算。继承它的 deadline 会让每次查询都在同一处超时、缓存永远
	// 建不完——注册表一旦被清空就卡死在这个循环里。故构建从 Store 的生命周期
	// 派生、用自己的预算,不跟随查询 deadline;应用关停一开始
	// (CancelBackgroundWork)就取消它,关库时再兜底。
	// 调用方 ctx 只透传主动取消:冷缓存时查询 deadline 总是先到,之后它的 Err
	// 恒为 DeadlineExceeded,应用退出全靠 Store 的生命周期这一路。
	// 回调里必须读调用方自己的 ctx:下面 ctx 会被改指 buildCtx,闭包若直接读 ctx,
	// 读到的是永远没被取消的 buildCtx,主动取消就再也传不进来。
	caller := ctx
	buildCtx, cancel := context.WithTimeout(store.lifetime, bucketCacheBuildTimeout)
	defer cancel()
	stop := context.AfterFunc(caller, func() {
		if caller.Err() == context.Canceled {
			cancel()
		}
	})
	defer stop()
	ctx = buildCtx
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO bucket_cache_timezones
		(timezone,aggregation_version,created_at) VALUES (?,?,?)`, timezone, version, timestamp(nowUTC()))
	if err != nil {
		return fmt.Errorf("register usage bucket cache: %w", err)
	}
	created, _ := result.RowsAffected()
	if created == 0 {
		return tx.Commit()
	}
	if err := store.rebuildBucketCacheTx(ctx, tx, timezone, version); err != nil {
		return err
	}
	return tx.Commit()
}

// RebuildCachedBuckets is the ingest/delete hook for every registered timezone.
func (store *Store) RebuildCachedBuckets(ctx context.Context, options QueryOptions) error {
	query := `SELECT timezone,aggregation_version FROM bucket_cache_timezones`
	args := []any{}
	if options.AggregationVersion != "" {
		query += " WHERE aggregation_version=?"
		args = append(args, options.AggregationVersion)
	}
	query += " ORDER BY timezone,aggregation_version"
	rows, err := store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query cached usage timezones: %w", err)
	}
	keys := make([][2]string, 0)
	for rows.Next() {
		var key [2]string
		if err := rows.Scan(&key[0], &key[1]); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, key := range keys {
		if err := store.rebuildOneBucketCache(ctx, key[0], key[1]); err != nil {
			return err
		}
	}
	return nil
}

func (store *Store) rebuildOneBucketCache(ctx context.Context, timezone, version string) error {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := store.rebuildBucketCacheTx(ctx, tx, timezone, version); err != nil {
		return err
	}
	return tx.Commit()
}

func (store *Store) rebuildBucketCacheTx(ctx context.Context, tx *sql.Tx, timezone, version string) error {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return fmt.Errorf("load usage bucket timezone: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_buckets
		WHERE timezone=? AND aggregation_version=?`, timezone, version); err != nil {
		return err
	}
	facts, err := queryAllAggregateFacts(ctx, tx)
	if err != nil {
		return err
	}
	groups := groupAggregateFacts(facts)
	for dimensions, items := range groups {
		values := cacheGroupValues(items, location)
		buckets := aggregate.BuildBuckets(values.facts, aggregate.Options{Location: location, Version: version})
		for _, bucket := range buckets {
			start := timestamp(bucket.StartAt)
			metrics := cachedBucketMetrics{Bucket: bucket, Kpis: values.kpis[start],
				PriceCoverage: values.coverage[start], KnownCostMicroUSD: values.knownCosts[start],
				LatencyMillis: values.latencies[start]}
			metrics.Kpis.P95LatencyMillis = percentile95(append([]int64(nil), metrics.LatencyMillis...))
			if err := insertCachedBucket(ctx, tx, dimensions, metrics); err != nil {
				return err
			}
		}
	}
	return nil
}

func (store *Store) rebuildRegisteredBucketCachesTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT timezone,aggregation_version
		FROM bucket_cache_timezones ORDER BY timezone,aggregation_version`)
	if err != nil {
		return fmt.Errorf("query registered usage bucket caches: %w", err)
	}
	keys := make([][2]string, 0)
	for rows.Next() {
		var key [2]string
		if err := rows.Scan(&key[0], &key[1]); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, key := range keys {
		if err := store.rebuildBucketCacheTx(ctx, tx, key[0], key[1]); err != nil {
			return err
		}
	}
	return nil
}

func groupAggregateFacts(facts []aggregateFact) map[aggregateDimensions][]aggregateFact {
	groups := make(map[aggregateDimensions][]aggregateFact)
	for _, item := range facts {
		provenance, _ := encodeProvenanceSources(item.provenance)
		key := aggregateDimensions{item.fact.Source, item.fact.Model, item.fact.Project,
			item.device, item.fact.Terminal, string(item.captureLevel), provenance}
		groups[key] = append(groups[key], item)
	}
	return groups
}

type cachedGroupValues struct {
	facts      []aggregate.Fact
	coverage   map[int64]usage.PriceCoverage
	knownCosts map[int64]int64
	kpis       map[int64]usage.DashboardKPIs
	latencies  map[int64][]int64
}

func cacheGroupValues(items []aggregateFact, location *time.Location) cachedGroupValues {
	values := cachedGroupValues{
		facts:      make([]aggregate.Fact, 0, len(items)),
		coverage:   make(map[int64]usage.PriceCoverage),
		knownCosts: make(map[int64]int64),
		kpis:       make(map[int64]usage.DashboardKPIs),
		latencies:  make(map[int64][]int64),
	}
	for _, item := range items {
		values.facts = append(values.facts, item.fact)
		start := timestamp(aggregate.BucketStart(item.fact.At, location))
		coverage := values.coverage[start]
		mergePriceCoverage(&coverage, item.priceCoverage)
		values.coverage[start] = coverage
		values.knownCosts[start] = saturatingAdd(values.knownCosts[start], item.knownCostMicroUSD)
		metrics := values.kpis[start]
		mergeDashboardKPIs(&metrics, item.kpis)
		values.kpis[start] = metrics
		values.latencies[start] = append(values.latencies[start], item.latencyMillis...)
	}
	return values
}

func insertCachedBucket(ctx context.Context, tx *sql.Tx, dimensions aggregateDimensions, value cachedBucketMetrics) error {
	value.MetricsVersion = cachedBucketMetricsVersion
	metrics, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_buckets
		(timezone,aggregation_version,bucket_start_utc,bucket_end_utc,source_tool,model,
		 project,device_id,terminal_id,capture_level,dimensions,provenance_sources_json,metrics_json,rebuilt_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, value.Bucket.Timezone, value.Bucket.Version, timestamp(value.Bucket.StartAt),
		timestamp(bucketEnd(value.Bucket)), dimensions.source, dimensions.model,
		dimensions.project, dimensions.device, dimensions.terminal, dimensions.capture,
		"{}", dimensions.provenance, string(metrics), timestamp(nowUTC()))
	if err != nil {
		return fmt.Errorf("insert usage bucket: %w", err)
	}
	return nil
}

func bucketEnd(bucket aggregate.Bucket) time.Time {
	location, err := time.LoadLocation(bucket.Timezone)
	if err != nil {
		location = time.UTC
	}
	return nextBucketStart(bucket.StartAt, location)
}

func sortedBucketStarts(grouped map[int64]usage.UsageBucket) []int64 {
	keys := make([]int64, 0, len(grouped))
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// WarmBucketCache 在后台预建桶缓存。首次构建是 O(全库)(真机 30~40 秒),
// 挂在用户查询上就是「打开用量页先看一次超时错误」;启动后预热掉,
// 用户点进去时走的是命中快路径。已注册时是零成本的存在性查询。
func (store *Store) WarmBucketCache(ctx context.Context, timezone string) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("usage store is closed")
	}
	return store.ensureBucketCache(ctx, timezone, defaultAggregationVersion)
}
