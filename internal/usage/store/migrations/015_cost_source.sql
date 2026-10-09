-- network_attempts.cost_source 记录冻结价来自哪里:catalog(精选表)/ litellm(社区价)/
-- 空(未定价,或 015 之前定的价)。SQLite 的 ADD COLUMN 没有 IF NOT EXISTS,而迁移文件每次
-- 开库都重放,所以加列放在 Go 侧(migration_cost_source.go),紧跟本文件在同一事务里执行。
-- 不建 cost_source 索引:按社区价统计经 pricing_snapshot_id 的现有索引定位(社区价快照的
-- version 以 litellm: 开头)。
-- 不回填旧行:读侧只认 cost_source='litellm',空来源与 catalog 对所有查询等价;回填要改写
-- 全部已定价行,真机 54 万行的库上让首次开库多阻塞 20~50 秒。
-- 早期开发版建过的一次性回填标记表一并清掉(不存在时是空操作)。
DROP TABLE IF EXISTS cost_source_backfill_done;
