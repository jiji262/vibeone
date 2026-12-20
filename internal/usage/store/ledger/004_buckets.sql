-- 半小时汇总缓存,全部可由事实重建。维度组合只存一次,指标是压缩过的 JSON(compact_text.go)。
CREATE TABLE bucket_cache_timezones (
    id INTEGER PRIMARY KEY,
    timezone TEXT NOT NULL, aggregation_version TEXT NOT NULL, created_at INTEGER NOT NULL,
    UNIQUE(timezone, aggregation_version)
);
CREATE TABLE bucket_dims (
    id INTEGER PRIMARY KEY,
    source_tool TEXT NOT NULL, model TEXT NOT NULL, project TEXT NOT NULL, device_id TEXT NOT NULL,
    terminal_id TEXT NOT NULL, capture_level TEXT NOT NULL, provenance_sources_json TEXT NOT NULL,
    UNIQUE(source_tool, model, project, device_id, terminal_id, capture_level, provenance_sources_json)
);
CREATE TABLE bucket_rows (
    zone INTEGER NOT NULL REFERENCES bucket_cache_timezones(id) ON DELETE CASCADE,
    bucket_start_utc INTEGER NOT NULL,
    dim INTEGER NOT NULL REFERENCES bucket_dims(id),
    metrics BLOB NOT NULL,
    PRIMARY KEY(zone, bucket_start_utc, dim)
) WITHOUT ROWID;
CREATE VIEW usage_buckets AS SELECT
    z.timezone AS timezone, z.aggregation_version AS aggregation_version,
    b.bucket_start_utc AS bucket_start_utc,
    d.source_tool AS source_tool, d.model AS model, d.project AS project, d.device_id AS device_id,
    d.terminal_id AS terminal_id, d.capture_level AS capture_level,
    d.provenance_sources_json AS provenance_sources_json,
    b.metrics AS metrics, b.dim AS dim
FROM bucket_cache_timezones z
JOIN bucket_rows b ON b.zone=z.id
JOIN bucket_dims d ON d.id=b.dim;
