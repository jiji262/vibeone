-- facts-only:一次性清空原文证据层与全文搜索层。
-- 这些数据全部是 ~/.claude / ~/.codex 源文件的衍生拷贝(真机曾三重存储膨胀到 29GB),
-- 写入侧已停(usage.RetainRawEvidence=false),token/费用/明细只依赖事实表。
-- 迁移文件每次启动重放,故用标记表把清理限定为一次:否则测试/运行期间写入的
-- 证据行会在每次重开库时被误删。FTS5 external-content 表先 'delete-all' 再清 content 表。
CREATE TABLE IF NOT EXISTS facts_only_prune_done (done INTEGER PRIMARY KEY);
INSERT INTO usage_origin_fts(usage_origin_fts) SELECT 'delete-all' WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
INSERT INTO usage_fts(usage_fts) SELECT 'delete-all' WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_origin_documents WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_documents WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_index_jobs WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_index_origins WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_chunks WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_stream_changes WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_streams WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_refs WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_manifests WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_gc_pending WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM segment_gc_pending WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifacts WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
INSERT OR IGNORE INTO facts_only_prune_done(done) VALUES (1);
