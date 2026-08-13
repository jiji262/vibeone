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
	fact          aggregate.Fact
	kpis          usage.DashboardKPIs
	device        string
	captureLevel  usage.CaptureLevel
	request       bool
	requestID     string
	provenance    []string
	priceCoverage usage.PriceCoverage
	legacyCalls   int64
	latencyMillis []int64
}

type aggregateDimensions struct {
	source, model, project, device, terminal, capture, provenance string
}

type cachedBucketMetrics struct {
	MetricsVersion int                 `json:"metricsVersion"`
	Bucket         aggregate.Bucket    `json:"bucket"`
	Kpis           usage.DashboardKPIs `json:"kpis"`
	PriceCoverage  usage.PriceCoverage `json:"priceCoverage"`
	LatencyMillis  []int64             `json:"latencyMillis,omitempty"`
}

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
		plain, coverage, kpis, latencies := cacheGroupValues(items, location)
		buckets := aggregate.BuildBuckets(plain, aggregate.Options{Location: location, Version: version})
		for _, bucket := range buckets {
			start := timestamp(bucket.StartAt)
			metrics := cachedBucketMetrics{Bucket: bucket, Kpis: kpis[start], PriceCoverage: coverage[start],
				LatencyMillis: latencies[start]}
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

func cacheGroupValues(items []aggregateFact, location *time.Location) ([]aggregate.Fact,
	map[int64]usage.PriceCoverage, map[int64]usage.DashboardKPIs, map[int64][]int64) {
	plain := make([]aggregate.Fact, 0, len(items))
	coverage := make(map[int64]usage.PriceCoverage)
	kpis := make(map[int64]usage.DashboardKPIs)
	latencies := make(map[int64][]int64)
	for _, item := range items {
		plain = append(plain, item.fact)
		start := timestamp(aggregate.BucketStart(item.fact.At, location))
		value := coverage[start]
		mergePriceCoverage(&value, item.priceCoverage)
		coverage[start] = value
		metrics := kpis[start]
		mergeDashboardKPIs(&metrics, item.kpis)
		kpis[start] = metrics
		latencies[start] = append(latencies[start], item.latencyMillis...)
	}
	return plain, coverage, kpis, latencies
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
