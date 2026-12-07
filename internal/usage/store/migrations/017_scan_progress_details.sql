-- scan_progress 补齐 imported / pending_work / phase / prepared_candidates 四列,
-- 让打开用量页时 Health 快照就能直接区分「有真实摄入/有待同步工作量」与「纯跳过」,
-- 不必干等下一条节流事件。SQLite 的 ADD COLUMN 没有 IF NOT EXISTS,而迁移每次开库重放,
-- 实际加列由 Go 侧 migration_scan_progress.go 在同一事务里幂等执行(O(1) 元数据改动)。
SELECT 1;
