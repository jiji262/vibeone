-- 旧布局 usage.db 的完整结构,由最后一版迁移链建库后原样导出;只给测试造旧库用。
-- 0.1.0 的库与它只差两处:没有 codex_durable_usage_done 表,scan_progress 少四列。
CREATE TABLE sessions (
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
CREATE TABLE session_edges (
    parent_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    child_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    relation TEXT NOT NULL DEFAULT 'parent',
    PRIMARY KEY(parent_id, child_id, relation)
);
CREATE TABLE logical_requests (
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
CREATE UNIQUE INDEX logical_requests_native_unique
    ON logical_requests(source_tool, native_id) WHERE native_id <> '';
CREATE TABLE network_attempts (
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
, cost_source TEXT NOT NULL DEFAULT '');
CREATE TABLE artifacts (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    content_hash TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    media_type TEXT NOT NULL DEFAULT '', filename TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0, captured_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full'))
);
CREATE TABLE events (
    id TEXT PRIMARY KEY,
    canonical_id TEXT NOT NULL UNIQUE,
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    request_id TEXT REFERENCES logical_requests(id) ON DELETE CASCADE,
    attempt_id TEXT REFERENCES network_attempts(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL, event_type TEXT NOT NULL, occurred_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL
);
CREATE TABLE observations (
    id TEXT PRIMARY KEY,
    provenance_key TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    subject_type TEXT NOT NULL, subject_id TEXT NOT NULL, kind TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL,
    rollup_excluded INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE artifact_refs (
    artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL, entity_id TEXT NOT NULL, field TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(artifact_id, entity_type, entity_id, field)
);
CREATE TABLE usage_buckets (
    id INTEGER PRIMARY KEY,
    timezone TEXT NOT NULL, aggregation_version TEXT NOT NULL,
    bucket_start_utc INTEGER NOT NULL, bucket_end_utc INTEGER NOT NULL,
    source_tool TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '', terminal_id TEXT NOT NULL DEFAULT '', capture_level TEXT NOT NULL DEFAULT '',
    dimensions TEXT NOT NULL DEFAULT '', provenance_sources_json TEXT NOT NULL DEFAULT '[]', metrics_json TEXT NOT NULL, rebuilt_at INTEGER NOT NULL,
    UNIQUE(timezone, aggregation_version, bucket_start_utc, source_tool, model, project, device_id, terminal_id, capture_level, dimensions, provenance_sources_json)
);
CREATE TABLE bucket_cache_timezones (
    timezone TEXT NOT NULL, aggregation_version TEXT NOT NULL, created_at INTEGER NOT NULL,
    PRIMARY KEY(timezone, aggregation_version)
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
CREATE TABLE collector_cursors (
    collector_id TEXT NOT NULL, scope TEXT NOT NULL DEFAULT '', source_tool TEXT NOT NULL,
    cursor TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '', offset INTEGER NOT NULL DEFAULT 0,
    tail_hash TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL,
    PRIMARY KEY(collector_id, scope)
);
CREATE TABLE scan_runs (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL, sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '', warnings_json TEXT NOT NULL DEFAULT '[]',
    started_at INTEGER NOT NULL, finished_at INTEGER NOT NULL
);
CREATE TABLE data_gaps (
    id TEXT PRIMARY KEY, source_tool TEXT NOT NULL, producer_id TEXT NOT NULL DEFAULT '',
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    from_utc INTEGER NOT NULL, to_utc INTEGER NOT NULL, reason TEXT NOT NULL, recorded_at INTEGER NOT NULL
);
CREATE TABLE collector_health (
    id TEXT NOT NULL UNIQUE, source_tool TEXT PRIMARY KEY, producer_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
    sequence_start INTEGER NOT NULL DEFAULT 0, sequence_end INTEGER NOT NULL DEFAULT 0,
    recoverable INTEGER NOT NULL DEFAULT 0, action TEXT NOT NULL DEFAULT '',
    last_attempt_at INTEGER NOT NULL, last_success_at INTEGER,
    discovered INTEGER NOT NULL DEFAULT 0, imported INTEGER NOT NULL DEFAULT 0,
    deduplicated INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE tombstones (
    entity_type TEXT NOT NULL, canonical_id TEXT NOT NULL, source_tool TEXT NOT NULL DEFAULT '',
    deleted_at INTEGER NOT NULL, reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(entity_type, canonical_id)
);
CREATE TABLE pricing_snapshots (
    id TEXT PRIMARY KEY, version TEXT NOT NULL UNIQUE, effective_at INTEGER NOT NULL,
    catalog_json TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL
);
CREATE TABLE price_entries (
    id TEXT PRIMARY KEY, snapshot_id TEXT NOT NULL REFERENCES pricing_snapshots(id) ON DELETE CASCADE,
    provider TEXT NOT NULL, billing_surface TEXT NOT NULL DEFAULT '', region TEXT NOT NULL DEFAULT '',
    tier TEXT NOT NULL DEFAULT '', model TEXT NOT NULL, effective_at INTEGER NOT NULL,
    prices_json TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '',
    UNIQUE(snapshot_id, provider, billing_surface, region, tier, model)
);
CREATE TABLE model_aliases (
    snapshot_id TEXT NOT NULL REFERENCES pricing_snapshots(id) ON DELETE CASCADE,
    provider TEXT NOT NULL, alias TEXT NOT NULL, canonical_model TEXT NOT NULL,
    PRIMARY KEY(snapshot_id, provider, alias)
);
CREATE TABLE settings (
    key TEXT PRIMARY KEY, value_json TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE TABLE bridge_events (
    envelope_id TEXT PRIMARY KEY, producer_id TEXT NOT NULL, sequence INTEGER NOT NULL,
    source_tool TEXT NOT NULL, event_json TEXT NOT NULL, occurred_at INTEGER NOT NULL,
    UNIQUE(producer_id, sequence)
);
CREATE TABLE producer_state (
    producer_id TEXT PRIMARY KEY, committed_sequence INTEGER NOT NULL DEFAULT 0,
    lease_high_watermark INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
CREATE TABLE usage_event_journal (
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL, payload_json TEXT NOT NULL, created_at INTEGER NOT NULL
);
CREATE TABLE search_documents (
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
CREATE VIRTUAL TABLE usage_fts USING fts5(
    content,
    content='search_documents',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER search_documents_ai AFTER INSERT ON search_documents BEGIN
    INSERT INTO usage_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER search_documents_ad AFTER DELETE ON search_documents BEGIN
    INSERT INTO usage_fts(usage_fts, rowid, content) VALUES ('delete', old.id, old.content);
END;
CREATE TRIGGER search_documents_au AFTER UPDATE ON search_documents BEGIN
    INSERT INTO usage_fts(usage_fts, rowid, content) VALUES ('delete', old.id, old.content);
    INSERT INTO usage_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER network_attempt_error_ai AFTER INSERT ON network_attempts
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
CREATE TRIGGER network_attempt_error_au AFTER UPDATE ON network_attempts BEGIN
    DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=new.id AND field='error';
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool, model, project, device_id, terminal_id, capture_level, occurred_at, provenance_sources_json)
    SELECT 'attempt', new.id, 'error', new.error, new.source_tool, new.model,
        COALESCE((SELECT s.project FROM logical_requests r LEFT JOIN sessions s ON s.id=r.session_id WHERE r.id=new.request_id),''),
        new.device_id, new.terminal_id, new.capture_level, new.started_at, json_array(new.source_tool) WHERE new.error <> '';
END;
CREATE TRIGGER network_attempt_error_ad AFTER DELETE ON network_attempts BEGIN
    DELETE FROM search_documents WHERE entity_type='attempt' AND entity_id=old.id;
END;
CREATE TRIGGER artifact_metadata_ai AFTER INSERT ON artifacts BEGIN
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool,
        capture_level, occurred_at, provenance_sources_json)
    VALUES ('artifact', new.id, 'binary_metadata', trim(new.media_type || ' ' || new.id),
        new.source_tool, new.capture_level, new.captured_at, json_array(new.source_tool))
    ON CONFLICT(entity_type, entity_id, field) DO UPDATE SET content=excluded.content,
        source_tool=excluded.source_tool, capture_level=excluded.capture_level, provenance_sources_json=excluded.provenance_sources_json,
        occurred_at=excluded.occurred_at;
END;
CREATE TRIGGER artifact_metadata_au AFTER UPDATE ON artifacts BEGIN
    UPDATE search_documents SET content=trim(new.media_type || ' ' || new.id),
        source_tool=new.source_tool, capture_level=new.capture_level, occurred_at=new.captured_at, provenance_sources_json=json_array(new.source_tool)
    WHERE entity_type='artifact' AND entity_id=new.id AND field='binary_metadata';
END;
CREATE TRIGGER artifact_metadata_ad AFTER DELETE ON artifacts BEGIN
    DELETE FROM search_documents WHERE entity_type='artifact' AND entity_id=old.id;
END;
CREATE INDEX sessions_filter_idx
    ON sessions(source_tool, model, project, terminal, capture_level, occurred_at);
CREATE INDEX sessions_native_time_idx ON sessions(source_tool, native_id, started_at);
CREATE INDEX session_edges_child_idx ON session_edges(child_id);
CREATE INDEX logical_requests_session_time_idx ON logical_requests(session_id, started_at);
CREATE INDEX logical_requests_filter_idx
    ON logical_requests(source_tool, model, terminal_id, capture_level, started_at);
CREATE INDEX network_attempts_request_time_idx ON network_attempts(request_id, started_at);
CREATE INDEX network_attempts_filter_idx
    ON network_attempts(source_tool, model, terminal_id, capture_level, started_at);
CREATE INDEX network_attempts_pricing_snapshot_idx ON network_attempts(pricing_snapshot_id);
CREATE INDEX events_session_time_idx ON events(session_id, occurred_at);
CREATE INDEX events_request_time_idx ON events(request_id, occurred_at);
CREATE INDEX events_attempt_time_idx ON events(attempt_id, occurred_at);
CREATE INDEX events_artifact_idx ON events(artifact_id);
CREATE INDEX observations_subject_source_time_idx
    ON observations(subject_id, source_tool, observed_at);
CREATE INDEX observations_artifact_idx ON observations(artifact_id);
CREATE INDEX artifact_refs_entity_idx ON artifact_refs(entity_type, entity_id);
CREATE INDEX legacy_usage_daily_source_date_idx ON legacy_usage_daily(source_tool, usage_date);
CREATE INDEX legacy_usage_daily_artifact_idx ON legacy_usage_daily(artifact_id);
CREATE INDEX usage_buckets_timezone_version_time_idx ON usage_buckets(timezone, aggregation_version, bucket_start_utc);
CREATE INDEX collector_cursors_source_time_idx ON collector_cursors(source_tool, updated_at);
CREATE INDEX scan_runs_source_time_idx ON scan_runs(source_tool, started_at);
CREATE INDEX data_gaps_source_time_idx ON data_gaps(source_tool, from_utc);
CREATE INDEX price_entries_lookup_idx ON price_entries(provider, model, billing_surface, region, tier, effective_at);
CREATE INDEX bridge_events_producer_sequence_idx ON bridge_events(producer_id, sequence);
CREATE INDEX sessions_time_id_idx ON sessions(ended_at DESC, id DESC);
CREATE INDEX logical_requests_time_id_idx ON logical_requests(started_at DESC, id DESC);
CREATE INDEX search_documents_filter_idx
    ON search_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
CREATE TABLE discovery_index (
    source_id TEXT NOT NULL, index_version TEXT NOT NULL, parser_version TEXT NOT NULL,
    path TEXT NOT NULL, file_id TEXT NOT NULL, size_bytes INTEGER NOT NULL,
    modified_at INTEGER NOT NULL, change_token TEXT NOT NULL,
    payload BLOB NOT NULL, payload_checksum TEXT NOT NULL, updated_at INTEGER NOT NULL,
    PRIMARY KEY(source_id, index_version, parser_version, path)
);
CREATE INDEX discovery_index_file_idx
    ON discovery_index(source_id, index_version, parser_version, file_id);
CREATE TABLE raw_streams (
    stream_id TEXT PRIMARY KEY,
    observation_id TEXT NOT NULL UNIQUE,
    active_generation INTEGER NOT NULL,
    active_root_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    updated_at INTEGER NOT NULL,
    CHECK(active_generation > 0)
);
CREATE TABLE artifact_manifests (
    root_id TEXT PRIMARY KEY REFERENCES artifacts(id) ON DELETE CASCADE,
    stream_id TEXT NOT NULL,
    generation INTEGER NOT NULL,
    observation_id TEXT NOT NULL,
    previous_root_id TEXT NOT NULL DEFAULT '',
    total_bytes INTEGER NOT NULL,
    format_version INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    CHECK(generation > 0 AND total_bytes >= 0 AND format_version = 1)
);
CREATE TABLE raw_chunks (
    root_id TEXT NOT NULL REFERENCES artifact_manifests(root_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    chunk_id TEXT NOT NULL,
    start_offset INTEGER NOT NULL,
    byte_length INTEGER NOT NULL,
    source_start INTEGER NOT NULL,
    first_line INTEGER NOT NULL,
    line_count INTEGER NOT NULL,
    owner_type TEXT NOT NULL CHECK(owner_type IN ('request','session')),
    owner_id TEXT NOT NULL,
    owner_confidence TEXT NOT NULL DEFAULT 'exact'
        CHECK(owner_confidence IN ('exact','inferred','conservative')),
    PRIMARY KEY(root_id, ordinal),
    UNIQUE(root_id, start_offset),
    CHECK(ordinal >= 0 AND start_offset >= 0 AND byte_length > 0),
    CHECK(source_start >= 0 AND first_line >= 0 AND line_count > 0)
);
CREATE TABLE artifact_gc_pending (
    root_id TEXT PRIMARY KEY,
    queued_at INTEGER NOT NULL
);
CREATE TABLE segment_gc_pending (
    chunk_id TEXT PRIMARY KEY,
    queued_at INTEGER NOT NULL
);
CREATE TABLE raw_stream_changes (
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    stream_id TEXT NOT NULL,
    observation_id TEXT NOT NULL,
    old_root_id TEXT NOT NULL DEFAULT '',
    new_root_id TEXT NOT NULL,
    generation INTEGER NOT NULL,
    changed_at INTEGER NOT NULL,
    UNIQUE(stream_id, new_root_id)
);
CREATE TRIGGER raw_chunks_gc_ad AFTER DELETE ON raw_chunks BEGIN
    INSERT OR IGNORE INTO segment_gc_pending(chunk_id,queued_at)
    VALUES (old.chunk_id, CAST((julianday('now') - 2440587.5) * 86400000000 AS INTEGER));
END;
CREATE INDEX artifact_manifests_stream_idx
    ON artifact_manifests(stream_id, generation, root_id);
CREATE INDEX raw_chunks_chunk_idx ON raw_chunks(chunk_id, root_id);
CREATE INDEX raw_chunks_owner_idx ON raw_chunks(owner_type, owner_id, root_id);
CREATE INDEX artifact_gc_pending_time_idx ON artifact_gc_pending(queued_at, root_id);
CREATE INDEX segment_gc_pending_time_idx ON segment_gc_pending(queued_at, chunk_id);
CREATE INDEX raw_stream_changes_order_idx ON raw_stream_changes(cursor);
CREATE TABLE search_index_origins (
    id TEXT PRIMARY KEY,
    source_kind TEXT NOT NULL,
    source_id TEXT NOT NULL,
    source_ordinal INTEGER NOT NULL DEFAULT 0,
    artifact_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    media_type TEXT NOT NULL,
    start_offset INTEGER NOT NULL DEFAULT 0,
    end_offset INTEGER NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL,
    UNIQUE(source_kind, source_id, source_ordinal),
    CHECK(start_offset >= 0 AND end_offset >= start_offset)
);
CREATE TABLE search_index_jobs (
    origin_id TEXT PRIMARY KEY REFERENCES search_index_origins(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE TABLE search_origin_documents (
    id INTEGER PRIMARY KEY,
    origin_id TEXT NOT NULL REFERENCES search_index_origins(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    field TEXT NOT NULL,
    source_ordinal INTEGER NOT NULL,
    content TEXT NOT NULL DEFAULT '',
    source_tool TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    project TEXT NOT NULL DEFAULT '',
    device_id TEXT NOT NULL DEFAULT '',
    terminal_id TEXT NOT NULL DEFAULT '',
    capture_level TEXT NOT NULL DEFAULT '',
    provenance_sources_json TEXT NOT NULL DEFAULT '[]',
    occurred_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE(origin_id, field, source_ordinal)
);
CREATE VIRTUAL TABLE usage_origin_fts USING fts5(
    content,
    content='search_origin_documents',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER search_origin_documents_ai AFTER INSERT ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER search_origin_documents_ad AFTER DELETE ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(usage_origin_fts, rowid, content) VALUES ('delete', old.id, old.content);
END;
CREATE TRIGGER search_origin_documents_au AFTER UPDATE ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(usage_origin_fts, rowid, content) VALUES ('delete', old.id, old.content);
    INSERT INTO usage_origin_fts(rowid, content) VALUES (new.id, new.content);
END;
CREATE TRIGGER search_origins_observation_ad AFTER DELETE ON observations BEGIN
    DELETE FROM search_index_origins WHERE source_kind='observation' AND source_id=old.id;
END;
CREATE TRIGGER search_origins_event_ad AFTER DELETE ON events BEGIN
    DELETE FROM search_index_origins WHERE source_kind='event' AND source_id=old.id;
END;
CREATE TRIGGER search_origins_request_ad AFTER DELETE ON logical_requests BEGIN
    DELETE FROM search_index_origins WHERE entity_type='request' AND entity_id=old.id;
END;
CREATE TRIGGER search_origins_session_ad AFTER DELETE ON sessions BEGIN
    DELETE FROM search_index_origins WHERE entity_type='session' AND entity_id=old.id;
END;
CREATE TRIGGER search_origins_attempt_ad AFTER DELETE ON network_attempts BEGIN
    DELETE FROM search_index_origins WHERE entity_type='attempt' AND entity_id=old.id;
END;
CREATE INDEX search_index_origins_artifact_idx
    ON search_index_origins(artifact_id, start_offset, end_offset);
CREATE INDEX search_index_origins_entity_idx
    ON search_index_origins(entity_type, entity_id);
CREATE INDEX search_index_jobs_order_idx
    ON search_index_jobs(attempts, updated_at, origin_id);
CREATE INDEX search_origin_documents_filter_idx
    ON search_origin_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
CREATE TABLE data_gap_exactness (
    id TEXT PRIMARY KEY REFERENCES data_gaps(id) ON DELETE CASCADE,
    exact INTEGER NOT NULL DEFAULT 0 CHECK(exact IN (0, 1))
);
CREATE TABLE discovery_record_generations (
    generation_id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    path TEXT NOT NULL,
    file_id TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK(size_bytes >= 0),
    modified_at INTEGER NOT NULL,
    change_token TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('staging', 'complete')),
    created_at INTEGER NOT NULL,
    completed_at INTEGER
);
CREATE TABLE discovery_record_entries (
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK(ordinal >= 0),
    record_key TEXT NOT NULL,
    end_offset INTEGER NOT NULL CHECK(end_offset > 0),
    line_number INTEGER NOT NULL CHECK(line_number > 0),
    score INTEGER NOT NULL CHECK(score > 0),
    PRIMARY KEY(generation_id, ordinal)
);
CREATE TABLE discovery_active_generations (
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    path TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    PRIMARY KEY(source_id, index_version, parser_version, path)
);
CREATE INDEX discovery_record_generations_scope_idx
    ON discovery_record_generations(source_id,index_version,parser_version,path,state);
CREATE INDEX discovery_record_entries_order_idx
    ON discovery_record_entries(generation_id,ordinal,line_number,end_offset);
CREATE INDEX discovery_record_entries_rank_idx
    ON discovery_record_entries(record_key,score DESC,line_number,generation_id);
CREATE INDEX discovery_active_generations_generation_idx
    ON discovery_active_generations(generation_id);
CREATE TABLE discovery_v2_prune_done (done INTEGER PRIMARY KEY);
CREATE TABLE discovery_scopes (
    scope_id INTEGER PRIMARY KEY,
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    UNIQUE(source_id, index_version, parser_version)
);
CREATE TABLE discovery_scope_paths (
    path_id INTEGER PRIMARY KEY,
    path TEXT NOT NULL UNIQUE
);
CREATE TABLE discovery_winners (
    scope_id INTEGER NOT NULL REFERENCES discovery_scopes(scope_id),
    record_key TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    path_id INTEGER NOT NULL REFERENCES discovery_scope_paths(path_id),
    line_number INTEGER NOT NULL,
    end_offset INTEGER NOT NULL,
    score INTEGER NOT NULL,
    PRIMARY KEY(scope_id, record_key)
);
CREATE INDEX discovery_winners_path_idx
    ON discovery_winners(scope_id, path_id, line_number);
CREATE TABLE scan_progress (
    source_tool TEXT PRIMARY KEY,
    discovered INTEGER NOT NULL,
    completed_candidates INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
, imported INTEGER NOT NULL DEFAULT 0, pending_work INTEGER NOT NULL DEFAULT 0, phase TEXT NOT NULL DEFAULT '', prepared_candidates INTEGER NOT NULL DEFAULT 0);
CREATE TABLE quick_tally (
    path TEXT NOT NULL,
    source_tool TEXT NOT NULL,
    model TEXT NOT NULL,
    project TEXT NOT NULL,
    terminal TEXT NOT NULL DEFAULT '',
    bucket_start INTEGER NOT NULL,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY(path, model, project, bucket_start)
);
CREATE INDEX quick_tally_bucket_idx ON quick_tally(bucket_start);
CREATE INDEX collector_cursors_path_idx ON collector_cursors(path);
CREATE TABLE facts_only_prune_done (done INTEGER PRIMARY KEY);
CREATE TABLE claude_call_identity_done (done INTEGER PRIMARY KEY);
CREATE TABLE telemetry_shell_bucket_prune_done (done INTEGER PRIMARY KEY);
CREATE TABLE local_zone_cache_prune_done (done INTEGER PRIMARY KEY);
CREATE TABLE codex_durable_usage_done (done INTEGER PRIMARY KEY);
INSERT INTO discovery_v2_prune_done(done) VALUES (1);
INSERT INTO facts_only_prune_done(done) VALUES (1);
INSERT INTO claude_call_identity_done(done) VALUES (1);
INSERT INTO telemetry_shell_bucket_prune_done(done) VALUES (1);
INSERT INTO local_zone_cache_prune_done(done) VALUES (1);
INSERT INTO codex_durable_usage_done(done) VALUES (1);
