-- 桶缓存作废一次:OTel 遥测骨架(零 token、零消息、零时长的会话/请求)此前被
-- 计进了桶,「会话数」因此虚高(真机当天 107 个会话里 42 个是壳,占 39%)。
-- 过滤加在聚合读侧(sessionCarriesActivity / recordHasUsage),只在重建桶时生效,
-- 所以存量桶必须清掉——注册表清空后,下次 dashboard 查询按新判据全量重建。
-- 与 011/012 同一模式:迁移每次开库重放,不设标记会把重建结果反复删掉。
CREATE TABLE IF NOT EXISTS telemetry_shell_bucket_reset_done (done INTEGER PRIMARY KEY);

DELETE FROM usage_buckets
WHERE NOT EXISTS (SELECT 1 FROM telemetry_shell_bucket_reset_done);
DELETE FROM bucket_cache_timezones
WHERE NOT EXISTS (SELECT 1 FROM telemetry_shell_bucket_reset_done);

INSERT OR IGNORE INTO telemetry_shell_bucket_reset_done(done) VALUES (1);
