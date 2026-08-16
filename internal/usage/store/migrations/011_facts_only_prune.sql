-- facts-only:一次性清空原文证据层与全文搜索层。
-- 这些数据全部是 ~/.claude / ~/.codex 源文件的衍生拷贝(真机曾三重存储膨胀到 29GB),
-- 写入侧已停(usage.RetainRawEvidence=false),token/费用/明细只依赖事实表。
-- 迁移文件每次启动重放,故用标记表把清理限定为一次:否则运行期间写入的证据行
-- 会在每次重开库时被误删。
-- FTS 收尾在 Go 侧(factsOnlyPruneFinalize):DELETE 内容表时 *_ad 触发器往倒排
-- 追加的是墓碑(fts5 删除即再索引一遍原文,真机 883MB 索引删完反涨到 1.5GB),
-- 必须随后对整表发一次 'delete-all' 复位——特殊命令没法在纯 SQL 里按标记条件
-- 执行,故标记写入也留给 Go。gc_pending 最后清:raw_chunks 的删除触发器会往
-- segment_gc_pending 里灌行。
CREATE TABLE IF NOT EXISTS facts_only_prune_done (done INTEGER PRIMARY KEY);
DELETE FROM search_origin_documents WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_documents WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_index_jobs WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM search_index_origins WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_chunks WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_stream_changes WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM raw_streams WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_refs WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_manifests WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifacts WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM artifact_gc_pending WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
DELETE FROM segment_gc_pending WHERE NOT EXISTS (SELECT 1 FROM facts_only_prune_done);
