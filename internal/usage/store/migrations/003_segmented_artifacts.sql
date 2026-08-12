CREATE TABLE IF NOT EXISTS raw_streams (
    stream_id TEXT PRIMARY KEY,
    observation_id TEXT NOT NULL UNIQUE,
    active_generation INTEGER NOT NULL,
    active_root_id TEXT NOT NULL REFERENCES artifacts(id) ON DELETE CASCADE,
    updated_at INTEGER NOT NULL,
    CHECK(active_generation > 0)
);

CREATE TABLE IF NOT EXISTS artifact_manifests (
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

CREATE TABLE IF NOT EXISTS raw_chunks (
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

CREATE TABLE IF NOT EXISTS artifact_gc_pending (
    root_id TEXT PRIMARY KEY,
    queued_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS segment_gc_pending (
    chunk_id TEXT PRIMARY KEY,
    queued_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS raw_stream_changes (
    cursor INTEGER PRIMARY KEY AUTOINCREMENT,
    stream_id TEXT NOT NULL,
    observation_id TEXT NOT NULL,
    old_root_id TEXT NOT NULL DEFAULT '',
    new_root_id TEXT NOT NULL,
    generation INTEGER NOT NULL,
    changed_at INTEGER NOT NULL,
    UNIQUE(stream_id, new_root_id)
);

CREATE TRIGGER IF NOT EXISTS raw_chunks_gc_ad AFTER DELETE ON raw_chunks BEGIN
    INSERT OR IGNORE INTO segment_gc_pending(chunk_id,queued_at)
    VALUES (old.chunk_id, CAST((julianday('now') - 2440587.5) * 86400000000 AS INTEGER));
END;

CREATE INDEX IF NOT EXISTS artifact_manifests_stream_idx
    ON artifact_manifests(stream_id, generation, root_id);
CREATE INDEX IF NOT EXISTS raw_chunks_chunk_idx ON raw_chunks(chunk_id, root_id);
CREATE INDEX IF NOT EXISTS raw_chunks_owner_idx ON raw_chunks(owner_type, owner_id, root_id);
CREATE INDEX IF NOT EXISTS artifact_gc_pending_time_idx ON artifact_gc_pending(queued_at, root_id);
CREATE INDEX IF NOT EXISTS segment_gc_pending_time_idx ON segment_gc_pending(queued_at, chunk_id);
CREATE INDEX IF NOT EXISTS raw_stream_changes_order_idx ON raw_stream_changes(cursor);

PRAGMA user_version = 3;
