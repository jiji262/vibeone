-- Claude 请求身份从「JSONL 行 uuid」改为「一次 API 调用(message.id+requestId)」。
-- Claude Code 把一次调用按 content block 拆成多行,每行 uuid 不同却带同一份(或流式
-- 中途快照的)usage:按行入库把同一次调用的输入/缓存重复累加,真机 30 天实测虚高约 2 倍。
--
-- 新旧身份产出不同的 canonical id,并存即双计,故换代时必须清空 claude-code 的事实与
-- 采集状态,由下一轮扫描按新语义重建。只清 claude-code:codex / relay 的口径未变。
-- 与 011 同样的一次性标记表:迁移文件每次启动重放,不设标记会把重建结果反复删掉。
CREATE TABLE IF NOT EXISTS claude_call_identity_done (done INTEGER PRIMARY KEY);

-- 采集状态:清 checkpoint 与 discovery 索引/记录,强制全量重解析。
DELETE FROM collector_cursors
WHERE collector_id='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM discovery_index
WHERE source_id='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM discovery_active_generations
WHERE source_id='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM discovery_winners WHERE scope_id IN (
    SELECT scope_id FROM discovery_scopes WHERE source_id='claude-code'
) AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM discovery_record_entries WHERE generation_id IN (
    SELECT generation_id FROM discovery_record_generations WHERE source_id='claude-code'
) AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM discovery_record_generations
WHERE source_id='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);

-- 事实:按行身份产出的旧尝试/请求/会话。events 没有来源列,靠 sessions/requests 的
-- ON DELETE CASCADE 带走;attempts 同样会被 request 级联,显式删是为了不依赖
-- PRAGMA foreign_keys 的当前取值。
DELETE FROM network_attempts WHERE request_id IN (
    SELECT id FROM logical_requests WHERE source_tool='claude-code'
) AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM logical_requests
WHERE source_tool='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM sessions
WHERE source_tool='claude-code' AND NOT EXISTS (SELECT 1 FROM claude_call_identity_done);

-- 桶缓存整体作废:注册表清空后,下次 dashboard 查询按新事实全量重建。
DELETE FROM usage_buckets WHERE NOT EXISTS (SELECT 1 FROM claude_call_identity_done);
DELETE FROM bucket_cache_timezones WHERE NOT EXISTS (SELECT 1 FROM claude_call_identity_done);

INSERT OR IGNORE INTO claude_call_identity_done(done) VALUES (1);
