-- Codex 新增持久化账本行 (type="token_usage_record") 与 thread_settings_applied 模型上下文。
-- 请求身份 (nativeId:token:rawTokenSeen) 会随着新纳入的 token_usage_record 改变序号,
-- 若保留旧 codex 事实行,重扫后会与新序号请求并存造成双计;同时旧的 codex-discovery-v1
-- 索引行也已换代为 codex-discovery-v2,必须一次性清理。
--
-- 注意:
-- 1. 迁移每次开库重放,必须用一次性标记表守卫,否则重启会把刚重建的 v2 索引和事实反复删空。
-- 2. 只定向删除 source_tool='codex' 的 usage_buckets 行,绝不清空 bucket_cache_timezones:
--    保留已注册时区让 claude-code/otel/relay 的桶缓存维持热态,避免大库首次查询触发数十秒全量重建,
--    而重扫进来的 codex 会话由 Ingest 增量写回桶缓存(收敛前由 quick_tally 兜底)。
CREATE TABLE IF NOT EXISTS codex_durable_usage_done (done INTEGER PRIMARY KEY);

DELETE FROM collector_cursors
WHERE collector_id='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM discovery_index
WHERE source_id='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM discovery_active_generations
WHERE source_id='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM discovery_winners WHERE scope_id IN (
    SELECT scope_id FROM discovery_scopes WHERE source_id='codex'
) AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM discovery_record_entries WHERE generation_id IN (
    SELECT generation_id FROM discovery_record_generations WHERE source_id='codex'
) AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM discovery_record_generations
WHERE source_id='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);

DELETE FROM events WHERE session_id IN (
    SELECT id FROM sessions WHERE source_tool='codex'
) AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM events WHERE request_id IN (
    SELECT id FROM logical_requests WHERE source_tool='codex'
) AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM observations
WHERE source_tool='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM network_attempts WHERE request_id IN (
    SELECT id FROM logical_requests WHERE source_tool='codex'
) AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM logical_requests
WHERE source_tool='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);
DELETE FROM sessions
WHERE source_tool='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);

DELETE FROM usage_buckets
WHERE source_tool='codex' AND NOT EXISTS (SELECT 1 FROM codex_durable_usage_done);

INSERT OR IGNORE INTO codex_durable_usage_done(done) VALUES (1);
