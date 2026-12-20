package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// bucketZone 是一份已登记的桶缓存:某时区按某聚合版本切出来的全部半小时桶。
type bucketZone struct {
	id                int64
	timezone, version string
}

func registeredBucketZones(ctx context.Context, db sqlQueryer) ([]bucketZone, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,timezone,aggregation_version
		FROM bucket_cache_timezones ORDER BY timezone,aggregation_version`)
	if err != nil {
		return nil, fmt.Errorf("query registered usage bucket caches: %w", err)
	}
	defer rows.Close()
	var zones []bucketZone
	for rows.Next() {
		var zone bucketZone
		if err := rows.Scan(&zone.id, &zone.timezone, &zone.version); err != nil {
			return nil, err
		}
		zones = append(zones, zone)
	}
	return zones, rows.Err()
}

// registerBucketZone 登记一份桶缓存;已登记过时 created 为 false。
func registerBucketZone(ctx context.Context, tx *sql.Tx, timezone, version string) (zone bucketZone, created bool, err error) {
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO bucket_cache_timezones
		(timezone,aggregation_version,created_at) VALUES (?,?,?)`, timezone, version, timestamp(nowUTC()))
	if err != nil {
		return zone, false, fmt.Errorf("register usage bucket cache: %w", err)
	}
	if inserted, err := result.RowsAffected(); err != nil || inserted == 0 {
		return zone, false, err
	}
	id, err := result.LastInsertId()
	return bucketZone{id, timezone, version}, err == nil, err
}

// bucketWriter 往一份桶缓存里写行。
type bucketWriter struct {
	tx   *sql.Tx
	zone bucketZone
	dims *dimInterner
}

func newBucketWriter(tx *sql.Tx, zone bucketZone) bucketWriter {
	return bucketWriter{tx: tx, zone: zone, dims: newDimInterner(tx)}
}

func (writer bucketWriter) insert(ctx context.Context, dimensions aggregateDimensions, value cachedBucketMetrics) error {
	value.MetricsVersion = cachedBucketMetricsVersion
	metrics, err := json.Marshal(value)
	if err != nil {
		return err
	}
	dim, err := writer.dims.intern(ctx, bucketDims, []any{dimensions.source, dimensions.model,
		dimensions.project, dimensions.device, dimensions.terminal, dimensions.capture, dimensions.provenance})
	if err != nil {
		return err
	}
	if _, err := writer.tx.ExecContext(ctx, `INSERT INTO bucket_rows(zone,bucket_start_utc,dim,metrics)
		VALUES (?,?,?,?)`, writer.zone.id, timestamp(value.Bucket.StartAt), dim, packText(string(metrics))); err != nil {
		return fmt.Errorf("insert usage bucket: %w", err)
	}
	return nil
}
