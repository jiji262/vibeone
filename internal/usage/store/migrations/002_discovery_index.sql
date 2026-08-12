CREATE INDEX IF NOT EXISTS bridge_events_producer_sequence_idx ON bridge_events(producer_id, sequence);
CREATE INDEX IF NOT EXISTS sessions_time_id_idx ON sessions(ended_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS logical_requests_time_id_idx ON logical_requests(started_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS search_documents_filter_idx
    ON search_documents(source_tool, model, project, terminal_id, capture_level, occurred_at, id);
CREATE TABLE IF NOT EXISTS discovery_index (
    source_id TEXT NOT NULL, index_version TEXT NOT NULL, parser_version TEXT NOT NULL,
    path TEXT NOT NULL, file_id TEXT NOT NULL, size_bytes INTEGER NOT NULL,
    modified_at INTEGER NOT NULL, change_token TEXT NOT NULL,
    payload BLOB NOT NULL, payload_checksum TEXT NOT NULL, updated_at INTEGER NOT NULL,
    PRIMARY KEY(source_id, index_version, parser_version, path)
);
CREATE INDEX IF NOT EXISTS discovery_index_file_idx
    ON discovery_index(source_id, index_version, parser_version, file_id);
PRAGMA user_version = 2;
