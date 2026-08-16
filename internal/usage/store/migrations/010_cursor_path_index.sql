-- quickTallyRows 的合成排除条件按 path 反查 collector_cursors(NOT EXISTS)。
-- 该表 PK 是 (collector_id, scope),path 无索引——真机 1.4 万 quick 行 × 7 千
-- cursor 行的相关子查询实测 39.9s,首扫完成后 dashboard 直接 15s 超时报
-- context deadline exceeded。
CREATE INDEX IF NOT EXISTS collector_cursors_path_idx ON collector_cursors(path);

PRAGMA user_version = 10;
