CREATE TABLE IF NOT EXISTS discovery_record_generations (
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

CREATE TABLE IF NOT EXISTS discovery_record_entries (
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL CHECK(ordinal >= 0),
    record_key TEXT NOT NULL,
    end_offset INTEGER NOT NULL CHECK(end_offset > 0),
    line_number INTEGER NOT NULL CHECK(line_number > 0),
    score INTEGER NOT NULL CHECK(score > 0),
    PRIMARY KEY(generation_id, ordinal)
);

CREATE TABLE IF NOT EXISTS discovery_active_generations (
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    path TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    PRIMARY KEY(source_id, index_version, parser_version, path)
);

CREATE TABLE IF NOT EXISTS discovery_record_winners (
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    record_key TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    path TEXT NOT NULL,
    line_number INTEGER NOT NULL,
    end_offset INTEGER NOT NULL,
    score INTEGER NOT NULL,
    PRIMARY KEY(source_id, index_version, parser_version, record_key)
);

CREATE INDEX IF NOT EXISTS discovery_record_generations_scope_idx
    ON discovery_record_generations(source_id,index_version,parser_version,path,state);
CREATE INDEX IF NOT EXISTS discovery_record_entries_order_idx
    ON discovery_record_entries(generation_id,ordinal,line_number,end_offset);
CREATE INDEX IF NOT EXISTS discovery_record_entries_rank_idx
    ON discovery_record_entries(record_key,score DESC,line_number,generation_id);
CREATE INDEX IF NOT EXISTS discovery_active_generations_generation_idx
    ON discovery_active_generations(generation_id);
CREATE INDEX IF NOT EXISTS discovery_record_winners_path_idx
    ON discovery_record_winners(source_id,index_version,parser_version,path,line_number);

-- Claude discovery moved to record generations under claude-discovery-v2. Rows written by the
-- superseded index version are unreachable: Load, Prune, and Invalidate are all scoped by
-- index_version, so nothing would ever delete them again.
--
-- 这条清理必须是一次性的。迁移文件每次开库重放,而版本号写死在这里:后来把索引版本
-- 升到 v3 时,每次启动都会把刚写好的 v3 行删光,表现为「重启后 discovery 索引永远
-- 复用不了、每个文件重新全量预检」。用标记表钉死为一次性,新版本号不再受它影响。
CREATE TABLE IF NOT EXISTS discovery_v2_prune_done (done INTEGER PRIMARY KEY);
DELETE FROM discovery_index WHERE source_id = 'claude-code'
    AND index_version <> 'claude-discovery-v2'
    AND NOT EXISTS (SELECT 1 FROM discovery_v2_prune_done);
INSERT OR IGNORE INTO discovery_v2_prune_done(done) VALUES (1);

PRAGMA user_version = 6;
