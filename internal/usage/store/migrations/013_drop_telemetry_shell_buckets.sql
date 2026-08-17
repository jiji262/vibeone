-- 清掉遥测骨架产生的桶行。OTel 通道推来的事件带 session/request id 却零活动,
-- 采集层为了让事件有父级必须物化成会话/请求,这些骨架此前被计进桶缓存,
-- 把「会话数」虚高(真机当天 107 个会话里 42 个是壳)。过滤已加在聚合读侧
-- (sessionCarriesActivity),但只在重建桶时生效,存量桶得在这里定向删掉。
--
-- 刻意只删 source_tool='otel' 的桶行,不清空 bucket_cache_timezones:
-- 清空注册表会让下一次 dashboard 查询触发全量重建,在 41 万事实行的真机库上
-- 要 30~40 秒,直接打爆 15 秒查询预算——上一版这么写导致页面连报 111 次
-- context deadline exceeded。定向删除是 O(桶行数),毫秒级。
-- 标记表名与上一版不同:旧标记已写进用户库,同名会让新逻辑永远跳过。
CREATE TABLE IF NOT EXISTS telemetry_shell_bucket_prune_done (done INTEGER PRIMARY KEY);

DELETE FROM usage_buckets
WHERE source_tool='otel'
  AND NOT EXISTS (SELECT 1 FROM telemetry_shell_bucket_prune_done);

INSERT OR IGNORE INTO telemetry_shell_bucket_prune_done(done) VALUES (1);
