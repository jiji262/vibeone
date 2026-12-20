-- 原文证据与全文搜索。日常运行不写这些表(usage.RetainRawEvidence=false),结构留给证据模式。
-- 指向会话/请求/attempt 的编号列声明成 INTEGER:存指纹时是整数,能直接用索引跟视图对上;
-- 视图不能当外键目标,删除事实时由 Go 侧显式带走这些行。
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
    session_id INTEGER, request_id INTEGER, attempt_id INTEGER,
    sequence INTEGER NOT NULL, event_type TEXT NOT NULL, occurred_at INTEGER NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    artifact_id TEXT REFERENCES artifacts(id) ON DELETE SET NULL
);
CREATE TABLE observations (
    id TEXT PRIMARY KEY,
    provenance_key TEXT NOT NULL UNIQUE,
    source_tool TEXT NOT NULL,
    subject_type TEXT NOT NULL, subject_id INTEGER NOT NULL, kind TEXT NOT NULL,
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
CREATE INDEX events_session_time_idx ON events(session_id, occurred_at);
CREATE INDEX events_request_time_idx ON events(request_id, occurred_at);
CREATE INDEX events_attempt_time_idx ON events(attempt_id, occurred_at);
CREATE INDEX events_artifact_idx ON events(artifact_id);
CREATE INDEX observations_subject_source_time_idx ON observations(subject_id, source_tool, observed_at);
CREATE INDEX observations_artifact_idx ON observations(artifact_id);
CREATE INDEX artifact_refs_entity_idx ON artifact_refs(entity_type, entity_id);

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
    owner_id INTEGER NOT NULL,
    owner_confidence TEXT NOT NULL DEFAULT 'exact'
        CHECK(owner_confidence IN ('exact','inferred','conservative')),
    PRIMARY KEY(root_id, ordinal),
    UNIQUE(root_id, start_offset),
    CHECK(ordinal >= 0 AND start_offset >= 0 AND byte_length > 0),
    CHECK(source_start >= 0 AND first_line >= 0 AND line_count > 0)
);
CREATE TABLE artifact_gc_pending (root_id TEXT PRIMARY KEY, queued_at INTEGER NOT NULL);
CREATE TABLE segment_gc_pending (chunk_id TEXT PRIMARY KEY, queued_at INTEGER NOT NULL);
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
CREATE INDEX artifact_manifests_stream_idx ON artifact_manifests(stream_id, generation, root_id);
CREATE INDEX raw_chunks_chunk_idx ON raw_chunks(chunk_id, root_id);
CREATE INDEX raw_chunks_owner_idx ON raw_chunks(owner_type, owner_id, root_id);
CREATE INDEX artifact_gc_pending_time_idx ON artifact_gc_pending(queued_at, root_id);
CREATE INDEX segment_gc_pending_time_idx ON segment_gc_pending(queued_at, chunk_id);

CREATE TABLE search_documents (
    id INTEGER PRIMARY KEY,
    entity_type TEXT NOT NULL,
    entity_id INTEGER NOT NULL,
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
CREATE INDEX search_documents_filter_idx
    ON search_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
CREATE VIRTUAL TABLE usage_fts USING fts5(
    content, content='search_documents', content_rowid='id', tokenize='unicode61 remove_diacritics 2'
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
CREATE TRIGGER artifact_metadata_ai AFTER INSERT ON artifacts BEGIN
    INSERT INTO search_documents(entity_type, entity_id, field, content, source_tool,
        capture_level, occurred_at, provenance_sources_json)
    VALUES ('artifact', new.id, 'binary_metadata', trim(new.media_type || ' ' || new.id),
        new.source_tool, new.capture_level, new.captured_at, json_array(new.source_tool))
    ON CONFLICT(entity_type, entity_id, field) DO UPDATE SET content=excluded.content,
        source_tool=excluded.source_tool, capture_level=excluded.capture_level,
        provenance_sources_json=excluded.provenance_sources_json, occurred_at=excluded.occurred_at;
END;
CREATE TRIGGER artifact_metadata_au AFTER UPDATE ON artifacts BEGIN
    UPDATE search_documents SET content=trim(new.media_type || ' ' || new.id),
        source_tool=new.source_tool, capture_level=new.capture_level, occurred_at=new.captured_at,
        provenance_sources_json=json_array(new.source_tool)
    WHERE entity_type='artifact' AND entity_id=new.id AND field='binary_metadata';
END;
CREATE TRIGGER artifact_metadata_ad AFTER DELETE ON artifacts BEGIN
    DELETE FROM search_documents WHERE entity_type='artifact' AND entity_id=old.id;
END;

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
    entity_id INTEGER NOT NULL,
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
    entity_id INTEGER NOT NULL,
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
    content, content='search_origin_documents', content_rowid='id', tokenize='unicode61 remove_diacritics 2'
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
CREATE INDEX search_index_origins_artifact_idx ON search_index_origins(artifact_id, start_offset, end_offset);
CREATE INDEX search_index_origins_entity_idx ON search_index_origins(entity_type, entity_id);
CREATE INDEX search_index_jobs_order_idx ON search_index_jobs(attempts, updated_at, origin_id);
CREATE INDEX search_origin_documents_filter_idx
    ON search_origin_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
