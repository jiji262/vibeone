CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    native_id TEXT NOT NULL,
    parent_id TEXT,
    project TEXT NOT NULL DEFAULT '',
    working_dir TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '',
    device_name TEXT NOT NULL DEFAULT '',
    device_os TEXT NOT NULL DEFAULT '',
    terminal_id TEXT NOT NULL DEFAULT '',
    terminal_device_id TEXT NOT NULL DEFAULT '',
    terminal_name TEXT NOT NULL DEFAULT '',
    terminal_kind TEXT NOT NULL DEFAULT '',
    message_count INTEGER NOT NULL DEFAULT 0,
    user_message_count INTEGER NOT NULL DEFAULT 0,
    active_seconds INTEGER NOT NULL DEFAULT 0,
    primary_model TEXT NOT NULL DEFAULT '',
    models_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT '',
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    started_at INTEGER NOT NULL,
    ended_at INTEGER NOT NULL,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER,
    model TEXT GENERATED ALWAYS AS (primary_model) VIRTUAL,
    terminal TEXT GENERATED ALWAYS AS (terminal_id) VIRTUAL,
    occurred_at INTEGER GENERATED ALWAYS AS (started_at) VIRTUAL,
    UNIQUE(source_tool, native_id)
);
CREATE TABLE IF NOT EXISTS session_edges (
    parent_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    child_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    relation TEXT NOT NULL DEFAULT 'parent',
    PRIMARY KEY(parent_id, child_id, relation)
);
CREATE TABLE IF NOT EXISTS logical_requests (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    source_tool TEXT NOT NULL,
    native_id TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '', device_name TEXT NOT NULL DEFAULT '', device_os TEXT NOT NULL DEFAULT '',
    terminal_id TEXT NOT NULL DEFAULT '', terminal_device_id TEXT NOT NULL DEFAULT '', terminal_name TEXT NOT NULL DEFAULT '', terminal_kind TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS logical_requests_native_unique
    ON logical_requests(source_tool, native_id) WHERE native_id <> '';
CREATE TABLE IF NOT EXISTS network_attempts (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    request_id TEXT NOT NULL REFERENCES logical_requests(id) ON DELETE CASCADE,
    source_tool TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
    billing_surface TEXT NOT NULL DEFAULT '', region TEXT NOT NULL DEFAULT '', tier TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '', device_name TEXT NOT NULL DEFAULT '', device_os TEXT NOT NULL DEFAULT '',
    terminal_id TEXT NOT NULL DEFAULT '', terminal_device_id TEXT NOT NULL DEFAULT '', terminal_name TEXT NOT NULL DEFAULT '', terminal_kind TEXT NOT NULL DEFAULT '',
    attempt_number INTEGER NOT NULL, tool_calls INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT '', http_status INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER,
    cost_micro_usd INTEGER, cost_covered INTEGER NOT NULL DEFAULT 0,
    cost_formula TEXT NOT NULL DEFAULT '', cost_unknown_reason TEXT NOT NULL DEFAULT '',
    pricing_snapshot_id TEXT REFERENCES pricing_snapshots(id) ON DELETE SET NULL
);
CREATE TABLE IF NOT EXISTS artifacts (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    content_hash TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    media_type TEXT NOT NULL DEFAULT '', filename TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0, captured_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full'))
);
CREATE TABLE IF NOT EXISTS events (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    request_id TEXT REFERENCES logical_requests(id) ON DELETE CASCADE,
    attempt_id TEXT REFERENCES network_attempts(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL, event_type TEXT NOT NULL, occurred_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL
);
CREATE TABLE IF NOT EXISTS observations (
    id TEXT PRIMARY KEY,
    provenance_key TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    subject_type TEXT NOT NULL, subject_id TEXT NOT NULL, kind TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL,
    rollup_excluded INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS artifact_refs (
    artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL, entity_id TEXT NOT NULL, field TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(artifact_id, entity_type, entity_id, field)
);
CREATE TABLE IF NOT EXISTS usage_buckets (
    id INTEGER PRIMARY KEY,
    timezone TEXT NOT NULL, aggregation_version TEXT NOT NULL,
    bucket_start_utc INTEGER NOT NULL, bucket_end_utc INTEGER NOT NULL,
    source_tool TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '', terminal_id TEXT NOT NULL DEFAULT '', capture_level TEXT NOT NULL DEFAULT '',
    dimensions TEXT NOT NULL DEFAULT '', provenance_sources_json TEXT NOT NULL DEFAULT '[]', metrics_json TEXT NOT NULL, rebuilt_at INTEGER NOT NULL,
    UNIQUE(timezone, aggregation_version, bucket_start_utc, source_tool, model, project, device_id, terminal_id, capture_level, dimensions, provenance_sources_json)
);
CREATE TABLE IF NOT EXISTS bucket_cache_timezones (
    timezone TEXT NOT NULL, aggregation_version TEXT NOT NULL, created_at INTEGER NOT NULL,
    PRIMARY KEY(timezone, aggregation_version)
);
CREATE TABLE IF NOT EXISTS legacy_usage_daily (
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
CREATE TABLE IF NOT EXISTS collector_cursors (
    collector_id TEXT NOT NULL, scope TEXT NOT NULL DEFAULT '', source_tool TEXT NOT NULL,
    cursor TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '', offset INTEGER NOT NULL DEFAULT 0,
    tail_hash TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL,
    PRIMARY KEY(collector_id, scope)
);
CREATE TABLE IF NOT EXISTS scan_runs (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL, sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '', warnings_json TEXT NOT NULL DEFAULT '[]',
    started_at INTEGER NOT NULL, finished_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS data_gaps (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    from_utc INTEGER NOT NULL, to_utc INTEGER NOT NULL, reason TEXT NOT NULL, recorded_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS collector_health (
    id TEXT NOT NULL UNIQUE, source_tool TEXT PRIMARY KEY, producer_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    last_attempt_at INTEGER NOT NULL, last_success_at INTEGER,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS tombstones (
    entity_type TEXT NOT NULL, canonical_id TEXT NOT NULL, source_tool TEXT NOT NULL DEFAULT '',
    deleted_at INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(entity_type, canonical_id)
);
CREATE TABLE IF NOT EXISTS pricing_snapshots (
    id TEXT PRIMARY KEY, version TEXT NOT NULL UNIQUE, effective_at INTEGER NOT NULL,
    catalog_json TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS price_entries (
    id TEXT PRIMARY KEY, snapshot_id TEXT NOT NULL REFERENCES pricing_snapshots(id) ON DELETE CASCADE,
    provider TEXT NOT NULL, billing_surface TEXT NOT NULL DEFAULT '', region TEXT NOT NULL DEFAULT '',
    tier TEXT NOT NULL DEFAULT '', model TEXT NOT NULL, effective_at INTEGER NOT NULL,
    prices_json TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '',
    UNIQUE(snapshot_id, provider, billing_surface, region, tier, model)
);
CREATE TABLE IF NOT EXISTS model_aliases (
    snapshot_id TEXT NOT NULL REFERENCES pricing_snapshots(id) ON DELETE CASCADE,
    provider TEXT NOT NULL, alias TEXT NOT NULL, canonical_model TEXT NOT NULL,
    PRIMARY KEY(snapshot_id, provider, alias)
);
CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY, value_json TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS bridge_events (
    envelope_id TEXT PRIMARY KEY, producer_id TEXT NOT NULL, sequence INTEGER NOT NULL,
    source_tool TEXT NOT NULL, event_json TEXT NOT NULL, occurred_at INTEGER NOT NULL,
    UNIQUE(producer_id, sequence)
);
CREATE TABLE IF NOT EXISTS producer_state (
    producer_id TEXT PRIMARY KEY, committed_sequence INTEGER NOT NULL DEFAULT 0,
    lease_high_watermark INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS usage_event_journal (
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL, payload_json TEXT NOT NULL, created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS search_documents (
    id INTEGER PRIMARY KEY,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    field TEXT NOT NULL,
    content TEXT NOT NULL DEFAULT '',
    metadata_json TEXT NOT NULL DEFAULT '',
    source_tool TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    project TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '',
    terminal_id TEXT NOT NULL DEFAULT '',
    capture_level TEXT NOT NULL DEFAULT '', provenance_sources_json TEXT NOT NULL DEFAULT '[]',
    occurred_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE(entity_type, entity_id, field)
);
CREATE VIRTUAL TABLE IF NOT EXISTS usage_fts USING fts5(
    content,
    content='search_documents',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS search_documents_ai AFTER INSERT ON search_documents BEGIN
    INSERT INTO usage_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER IF NOT EXISTS search_documents_ad AFTER DELETE ON search_documents BEGIN
    INSERT INTO usage_fts(usage_fts, rowid, content) VALUES ('delete', old.id, old.content);
END;
CREATE TRIGGER IF NOT EXISTS search_documents_au AFTER UPDATE ON search_documents BEGIN
    INSERT INTO usage_fts(usage_fts, rowid, content) VALUES ('delete', old.id, old.content);
    INSERT INTO usage_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER IF NOT EXISTS network_attempt_error_ai AFTER INSERT ON network_attempts
WHEN new.error <> '' BEGIN
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool, model, project, device_id, terminal_id, capture_level, occurred_at, provenance_sources_json)
    VALUES ('attempt', new.id, 'error', new.error, new.source_tool, new.model,
        COALESCE((SELECT s.project FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id WHERE r.id=new.request_id),''),
        new.device_id, new.terminal_id, new.capture_level, new.started_at, json_array(new.source_tool))
    ON CONFLICT(entity_type, entity_id, field) DO UPDATE SET content=excluded.content,
        source_tool=excluded.source_tool, model=excluded.model, project=excluded.project, device_id=excluded.device_id,
        terminal_id=excluded.terminal_id, capture_level=excluded.capture_level, provenance_sources_json=excluded.provenance_sources_json,
        occurred_at=excluded.occurred_at;
END;
CREATE TRIGGER IF NOT EXISTS network_attempt_error_au AFTER UPDATE ON network_attempts BEGIN
    DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=new.id AND field='error';
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool, model, project, device_id, terminal_id, capture_level, occurred_at, provenance_sources_json)
    SELECT 'attempt', new.id, 'error', new.error, new.source_tool, new.model,
        COALESCE((SELECT s.project FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id WHERE r.id=new.request_id),''),
        new.device_id, new.terminal_id, new.capture_level, new.started_at, json_array(new.source_tool) WHERE new.error <> '';
END;
CREATE TRIGGER IF NOT EXISTS network_attempt_error_ad AFTER DELETE ON network_attempts BEGIN
    DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=old.id;
END;
DROP TRIGGER IF EXISTS artifact_metadata_ai;
CREATE TRIGGER artifact_metadata_ai AFTER INSERT ON artifacts BEGIN
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool,
        capture_level, occurred_at, provenance_sources_json)
    VALUES ('artifact', new.id, 'binary_metadata', trim(new.media_type || ' ' || new.id),
        new.source_tool, new.capture_level, new.captured_at, json_array(new.source_tool))
    ON CONFLICT(entity_type, entity_id, field) DO UPDATE SET content=excluded.content,
        source_tool=excluded.source_tool, capture_level=excluded.capture_level, provenance_sources_json=excluded.provenance_sources_json,
        occurred_at=excluded.occurred_at;
END;
DROP TRIGGER IF EXISTS artifact_metadata_au;
CREATE TRIGGER artifact_metadata_au AFTER UPDATE ON artifacts BEGIN
    UPDATE search_documents SET content=trim(new.media_type || ' ' || new.id),
        source_tool=new.source_tool, capture_level=new.capture_level, occurred_at=new.captured_at, provenance_sources_json=json_array(new.source_tool)
    WHERE entity_type='artifact' AND entity_id=new.id AND field='binary_metadata';
END;
UPDATE search_documents SET content=(SELECT trim(a.media_type || ' ' || a.id) FROM artifacts a
    WHERE a.id=search_documents.entity_id)
    WHERE entity_type='artifact' AND field='binary_metadata';
CREATE TRIGGER IF NOT EXISTS artifact_metadata_ad AFTER DELETE ON artifacts BEGIN
    DELETE FROM search_documents WHERE entity_type='artifact' AND entity_id=old.id;
END;
CREATE INDEX IF NOT EXISTS sessions_filter_idx
    ON sessions(source_tool, model, project, terminal, capture_level, occurred_at);
CREATE INDEX IF NOT EXISTS sessions_native_time_idx ON sessions(source_tool, native_id, started_at);
CREATE INDEX IF NOT EXISTS session_edges_child_idx ON session_edges(child_id);
CREATE INDEX IF NOT EXISTS logical_requests_session_time_idx ON logical_requests(session_id, started_at);
CREATE INDEX IF NOT EXISTS logical_requests_filter_idx
    ON logical_requests(source_tool, model, terminal_id, capture_level, started_at);
CREATE INDEX IF NOT EXISTS network_attempts_request_time_idx ON network_attempts(request_id, started_at);
CREATE INDEX IF NOT EXISTS network_attempts_filter_idx
    ON network_attempts(source_tool, model, terminal_id, capture_level, started_at);
CREATE INDEX IF NOT EXISTS network_attempts_pricing_snapshot_idx ON network_attempts(pricing_snapshot_id);
CREATE INDEX IF NOT EXISTS events_session_time_idx ON events(session_id, occurred_at);
CREATE INDEX IF NOT EXISTS events_request_time_idx ON events(request_id, occurred_at);
CREATE INDEX IF NOT EXISTS events_attempt_time_idx ON events(attempt_id, occurred_at);
CREATE INDEX IF NOT EXISTS events_artifact_idx ON events(artifact_id);
CREATE INDEX IF NOT EXISTS observations_subject_source_time_idx
    ON observations(subject_id, source_tool, observed_at);
CREATE INDEX IF NOT EXISTS observations_artifact_idx ON observations(artifact_id);
CREATE INDEX IF NOT EXISTS artifact_refs_entity_idx ON artifact_refs(entity_type, entity_id);
CREATE INDEX IF NOT EXISTS legacy_usage_daily_source_date_idx ON legacy_usage_daily(source_tool, usage_date);
CREATE INDEX IF NOT EXISTS legacy_usage_daily_artifact_idx ON legacy_usage_daily(artifact_id);
CREATE INDEX IF NOT EXISTS usage_buckets_timezone_version_time_idx ON usage_buckets(timezone, aggregation_version, bucket_start_utc);
CREATE INDEX IF NOT EXISTS collector_cursors_source_time_idx ON collector_cursors(source_tool, updated_at);
CREATE INDEX IF NOT EXISTS scan_runs_source_time_idx ON scan_runs(source_tool, started_at);
CREATE INDEX IF NOT EXISTS data_gaps_source_time_idx ON data_gaps(source_tool, from_utc);
CREATE INDEX IF NOT EXISTS price_entries_lookup_idx ON price_entries(provider, model, billing_surface, region, tier, effective_at);
