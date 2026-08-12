CREATE TABLE IF NOT EXISTS search_index_origins (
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

CREATE TABLE IF NOT EXISTS search_index_jobs (
    origin_id TEXT PRIMARY KEY REFERENCES search_index_origins(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS search_origin_documents (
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

CREATE VIRTUAL TABLE IF NOT EXISTS usage_origin_fts USING fts5(
    content,
    content='search_origin_documents',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS search_origin_documents_ai AFTER INSERT ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(rowid, content) VALUES (new.id, new.content);
END;

CREATE TRIGGER IF NOT EXISTS search_origin_documents_ad AFTER DELETE ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(usage_origin_fts, rowid, content) VALUES ('delete', old.id, old.content);
END;

CREATE TRIGGER IF NOT EXISTS search_origin_documents_au AFTER UPDATE ON search_origin_documents BEGIN
    INSERT INTO usage_origin_fts(usage_origin_fts, rowid, content) VALUES ('delete', old.id, old.content);
    INSERT INTO usage_origin_fts(rowid, content) VALUES (new.id, new.content);
END;

CREATE TRIGGER IF NOT EXISTS search_origins_observation_ad AFTER DELETE ON observations BEGIN
    DELETE FROM search_index_origins WHERE source_kind='observation' AND source_id=old.id;
END;

CREATE TRIGGER IF NOT EXISTS search_origins_event_ad AFTER DELETE ON events BEGIN
    DELETE FROM search_index_origins WHERE source_kind='event' AND source_id=old.id;
END;

CREATE TRIGGER IF NOT EXISTS search_origins_request_ad AFTER DELETE ON logical_requests BEGIN
    DELETE FROM search_index_origins WHERE entity_type='request' AND entity_id=old.id;
END;

CREATE TRIGGER IF NOT EXISTS search_origins_session_ad AFTER DELETE ON sessions BEGIN
    DELETE FROM search_index_origins WHERE entity_type='session' AND entity_id=old.id;
END;

CREATE TRIGGER IF NOT EXISTS search_origins_attempt_ad AFTER DELETE ON network_attempts BEGIN
    DELETE FROM search_index_origins WHERE entity_type='attempt' AND entity_id=old.id;
END;

CREATE INDEX IF NOT EXISTS search_index_origins_artifact_idx
    ON search_index_origins(artifact_id, start_offset, end_offset);
CREATE INDEX IF NOT EXISTS search_index_origins_entity_idx
    ON search_index_origins(entity_type, entity_id);
CREATE INDEX IF NOT EXISTS search_index_jobs_order_idx
    ON search_index_jobs(attempts, updated_at, origin_id);
CREATE INDEX IF NOT EXISTS search_origin_documents_filter_idx
    ON search_origin_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
