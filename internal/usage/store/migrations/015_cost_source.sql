-- network_attempts.cost_source 记录冻结价来自哪里:catalog(精选表)/ litellm(社区价)/
-- 空(未定价)。SQLite 的 ADD COLUMN 没有 IF NOT EXISTS,而迁移文件每次开库都重放,
-- 所以加列、建索引与回填放在 Go 侧(migration_cost_source.go),紧跟本文件在同一事务里执行。
-- 这里只建一次性回填标记表,与 011~014 同一模式。
CREATE TABLE IF NOT EXISTS cost_source_backfill_done (done INTEGER PRIMARY KEY);
