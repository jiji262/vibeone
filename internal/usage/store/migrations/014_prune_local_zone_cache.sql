-- 清掉时区名写成字面量 "Local" 的桶缓存。预热首版用 time.Local.String() 取名,
-- 未设 TZ 时它返回 "Local" 而非 IANA 名,而前端查询用的是 Intl 给出的
-- Asia/Shanghai 之类——等于建了一份没人会命中的全量缓存,白占几万行。
-- 顺带补删 otel 桶行:遥测请求(非会话)同样会产桶,读侧虽已挡住,留着只是噪音。
-- 与前几个迁移同一模式:一次性标记,免得每次开库重放时把新数据反复删掉。
CREATE TABLE IF NOT EXISTS local_zone_cache_prune_done (done INTEGER PRIMARY KEY);

DELETE FROM usage_buckets
WHERE (timezone='Local' OR source_tool='otel')
  AND NOT EXISTS (SELECT 1 FROM local_zone_cache_prune_done);
DELETE FROM bucket_cache_timezones
WHERE timezone='Local'
  AND NOT EXISTS (SELECT 1 FROM local_zone_cache_prune_done);

INSERT OR IGNORE INTO local_zone_cache_prune_done(done) VALUES (1);
