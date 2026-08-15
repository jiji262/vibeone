-- 扫描进行中的进度快照。collector_health/scan_runs 只在终态写入,进行中的进度
-- 此前只活在事件流里——新打开的页面拿不到快照,要等下一条节流事件(大文件处理
-- 中间隔可达分钟级)。RecordScanProgress 在同一短事务里 upsert 这张表,
-- healthFrom 只投影"新鲜且未完成"的行。
CREATE TABLE IF NOT EXISTS scan_progress (
    source_tool TEXT PRIMARY KEY,
    discovered INTEGER NOT NULL,
    completed_candidates INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

PRAGMA user_version = 8;
