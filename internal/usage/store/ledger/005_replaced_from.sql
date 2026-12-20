-- 续写过的 Codex 会话有好几份日志,旧编号的调用随着读到的日志一段段换:replaced_from 记着从哪一刻起已经换成新编号,
-- 初值表示还没换过。
ALTER TABLE superseded_sessions ADD COLUMN replaced_from INTEGER NOT NULL DEFAULT 9223372036854775807;
