-- 采集进度、来源状态与扫描索引。扫描索引只是日志文件的派生缓存,丢了会在下一次扫描重建。
CREATE TABLE collector_cursors (
    collector_id TEXT NOT NULL, scope TEXT NOT NULL DEFAULT '', source_tool TEXT NOT NULL,
    cursor BLOB NOT NULL, path TEXT NOT NULL DEFAULT '', offset INTEGER NOT NULL DEFAULT 0,
    tail_hash TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL,
    PRIMARY KEY(collector_id, scope)
) WITHOUT ROWID;
-- 快速估计行按 path 反查 checkpoint,没有这个索引看板会超时。
CREATE INDEX collector_cursors_path_idx ON collector_cursors(path);

-- 0.1.0 给 Codex 调用编的号与现在不同。转换时这些会话照搬过来并记在这里:日志重新解析出调用时,从那一刻起的
-- 旧编号 Codex 调用换成新编号的(换到了哪里见 005);更早的、日志已经不在的旧记录一直留着。
CREATE TABLE superseded_sessions (session INTEGER PRIMARY KEY) WITHOUT ROWID;

CREATE TABLE scan_runs (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL, sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '', warnings_json TEXT NOT NULL DEFAULT '[]',
    started_at INTEGER NOT NULL, finished_at INTEGER NOT NULL
);
CREATE INDEX scan_runs_source_time_idx ON scan_runs(source_tool, started_at);
CREATE TABLE data_gaps (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    from_utc INTEGER NOT NULL, to_utc INTEGER NOT NULL, reason TEXT NOT NULL, recorded_at INTEGER NOT NULL
);
CREATE INDEX data_gaps_source_time_idx ON data_gaps(source_tool, from_utc);
CREATE TABLE data_gap_exactness (
    id TEXT PRIMARY KEY REFERENCES data_gaps(id) ON DELETE CASCADE,
    exact INTEGER NOT NULL DEFAULT 0 CHECK(exact IN (0, 1))
);
CREATE TABLE collector_health (
    id TEXT NOT NULL UNIQUE, source_tool TEXT PRIMARY KEY, producer_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    last_attempt_at INTEGER NOT NULL, last_success_at INTEGER,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE scan_progress (
    source_tool TEXT PRIMARY KEY,
    discovered INTEGER NOT NULL, completed_candidates INTEGER NOT NULL, updated_at INTEGER NOT NULL,
    imported INTEGER NOT NULL DEFAULT 0, pending_work INTEGER NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT '', prepared_candidates INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE tombstones (
    entity_type TEXT NOT NULL, canonical_id TEXT NOT NULL, source_tool TEXT NOT NULL DEFAULT '',
    deleted_at INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(entity_type, canonical_id)
) WITHOUT ROWID;
CREATE TABLE settings (
    key TEXT PRIMARY KEY, value_json TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE TABLE usage_event_journal (
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL, payload_json TEXT NOT NULL, created_at INTEGER NOT NULL
);
CREATE TABLE legacy_usage_daily (
    id TEXT PRIMARY KEY, provenance_key TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL, usage_date TEXT NOT NULL, timezone TEXT NOT NULL,
    provider_calls INTEGER NOT NULL DEFAULT 0, turns_total INTEGER NOT NULL DEFAULT 0,
    valid_turns_total INTEGER NOT NULL DEFAULT 0, invalid_turns_total INTEGER NOT NULL DEFAULT 0,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER, total_tokens INTEGER,
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL, imported_at INTEGER NOT NULL,
    UNIQUE(source_tool, usage_date, timezone)
);
CREATE INDEX legacy_usage_daily_artifact_idx ON legacy_usage_daily(artifact_id);
CREATE TABLE quick_tally (
    path TEXT NOT NULL, source_tool TEXT NOT NULL, model TEXT NOT NULL, project TEXT NOT NULL,
    terminal TEXT NOT NULL DEFAULT '', bucket_start INTEGER NOT NULL,
    input_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL,
    PRIMARY KEY(path, model, project, bucket_start)
) WITHOUT ROWID;
CREATE INDEX quick_tally_bucket_idx ON quick_tally(bucket_start);

CREATE TABLE discovery_index (
    source_id TEXT NOT NULL, index_version TEXT NOT NULL, parser_version TEXT NOT NULL, path TEXT NOT NULL,
    file_id TEXT NOT NULL, size_bytes INTEGER NOT NULL, modified_at INTEGER NOT NULL, change_token TEXT NOT NULL,
    payload BLOB NOT NULL, payload_checksum TEXT NOT NULL, updated_at INTEGER NOT NULL,
    PRIMARY KEY(source_id, index_version, parser_version, path)
) WITHOUT ROWID;
-- 每个文件一代:扫描时先写不可见的一代(active=0),提交时顶替旧的一代并立即删掉旧行。
-- last_* 是已写入的最后一条候选,用来校验下一页接得上;被同键高分行淘汰的候选不必留行。
CREATE TABLE discovery_generations (
    id INTEGER PRIMARY KEY,
    stage TEXT NOT NULL UNIQUE,
    source_id TEXT NOT NULL, index_version TEXT NOT NULL, parser_version TEXT NOT NULL, path TEXT NOT NULL,
    file_id TEXT NOT NULL, size_bytes INTEGER NOT NULL, modified_at INTEGER NOT NULL, change_token TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 0 CHECK(active IN (0, 1)),
    last_ordinal INTEGER NOT NULL DEFAULT -1, last_line INTEGER NOT NULL DEFAULT 0, last_offset INTEGER NOT NULL DEFAULT 0,
    activity_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX discovery_generations_active_idx
    ON discovery_generations(source_id, index_version, parser_version, path) WHERE active=1;
-- 每个文件每个键只留一行:同一文件内得分最高、同分最早的那条。跨文件的胜者查询时现算。
CREATE TABLE discovery_records (
    generation INTEGER NOT NULL REFERENCES discovery_generations(id) ON DELETE CASCADE,
    record_key INTEGER NOT NULL,
    line_number INTEGER NOT NULL, end_offset INTEGER NOT NULL, score INTEGER NOT NULL,
    PRIMARY KEY(generation, record_key)
) WITHOUT ROWID;
CREATE INDEX discovery_records_key_idx ON discovery_records(record_key, score);
