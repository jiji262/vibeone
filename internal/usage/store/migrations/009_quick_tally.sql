-- 快速通道:vibe-usage 式轻解析的 30 分钟桶。首扫的完整管线(证据/事实/索引)要
-- 数小时,这张表让 KPI/趋势/分布在几分钟内先出数。合成规则:文件一旦有
-- collector_cursors checkpoint(完整管线已消化),它的 quick 行即被查询排除——
-- 完整数据逐文件顶替快速估计,自然收敛,无需删除簿记。
CREATE TABLE IF NOT EXISTS quick_tally (
    path TEXT NOT NULL,
    source_tool TEXT NOT NULL,
    model TEXT NOT NULL,
    project TEXT NOT NULL,
    terminal TEXT NOT NULL DEFAULT '',
    bucket_start INTEGER NOT NULL,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY(path, model, project, bucket_start)
);
CREATE INDEX IF NOT EXISTS quick_tally_bucket_idx ON quick_tally(bucket_start);

PRAGMA user_version = 9;
