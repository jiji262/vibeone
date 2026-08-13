-- discovery_record_winners 每行都完整存了 source_id/index_version/parser_version 三个
-- 重复字符串 + 平均 155 字节的绝对路径, 而这套宽键还被主键和 path_idx 各复制一遍。
-- 真机实测: 28 个源文件写出 296017 行, 该表连同两个索引占 188 MB(全库 46%)。
--
-- 宽键其实是两个独立维度: 主键用 (source_id,index_version,parser_version)(不含 path),
-- path 只是「哪个文件胜出」的值。分别驻留成整数。
CREATE TABLE IF NOT EXISTS discovery_scopes (
    scope_id INTEGER PRIMARY KEY,
    source_id TEXT NOT NULL,
    index_version TEXT NOT NULL,
    parser_version TEXT NOT NULL,
    UNIQUE(source_id, index_version, parser_version)
);

CREATE TABLE IF NOT EXISTS discovery_scope_paths (
    path_id INTEGER PRIMARY KEY,
    path TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS discovery_winners (
    scope_id INTEGER NOT NULL REFERENCES discovery_scopes(scope_id),
    record_key TEXT NOT NULL,
    generation_id TEXT NOT NULL REFERENCES discovery_record_generations(generation_id),
    path_id INTEGER NOT NULL REFERENCES discovery_scope_paths(path_id),
    line_number INTEGER NOT NULL,
    end_offset INTEGER NOT NULL,
    score INTEGER NOT NULL,
    PRIMARY KEY(scope_id, record_key)
);

CREATE INDEX IF NOT EXISTS discovery_winners_path_idx
    ON discovery_winners(scope_id, path_id, line_number);

-- 搬运既有数据, 而不是丢掉重建: winners 虽是派生投影, 但只在下次 activate 时才重算,
-- 期间重复检测会短暂失明并可能重复导入。
INSERT OR IGNORE INTO discovery_scopes(source_id, index_version, parser_version)
    SELECT DISTINCT source_id, index_version, parser_version FROM discovery_record_winners;
INSERT OR IGNORE INTO discovery_scope_paths(path)
    SELECT DISTINCT path FROM discovery_record_winners;
INSERT OR IGNORE INTO discovery_winners(
    scope_id, record_key, generation_id, path_id, line_number, end_offset, score)
    SELECT scopes.scope_id, old.record_key, old.generation_id, paths.path_id,
        old.line_number, old.end_offset, old.score
    FROM discovery_record_winners old
    JOIN discovery_scopes scopes ON scopes.source_id = old.source_id
        AND scopes.index_version = old.index_version
        AND scopes.parser_version = old.parser_version
    JOIN discovery_scope_paths paths ON paths.path = old.path;

-- 幂等: migration 每次启动都重跑。006 的 CREATE TABLE IF NOT EXISTS 会在下次启动时把
-- 这张旧表重新建成空表, 于是上面三条 INSERT 搬 0 行, 这里再次 DROP。留下的只是每次启动
-- 建一张空表又删掉, 代价可忽略, 换来的是这条 migration 无需依赖「旧表是否还在」。
DROP TABLE IF EXISTS discovery_record_winners;

PRAGMA user_version = 7;
