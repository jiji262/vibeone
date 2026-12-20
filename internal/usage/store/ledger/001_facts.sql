-- 用量账本的事实部分。每次调用只占一行整数:编号存 usage.CompactID 的 63 位指纹,
-- 重复文本(工具/模型/设备/计价说明等)进维度表,与请求同时刻同用量的 attempt 并在请求行里。
-- 读取走文末三张与旧库同名同列的视图;写入只改底表(fact_writer.go)。
CREATE TABLE pricing_snapshots (
    id TEXT PRIMARY KEY, version TEXT NOT NULL UNIQUE, effective_at INTEGER NOT NULL,
    catalog_json TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE projects (
    id INTEGER PRIMARY KEY,
    project TEXT NOT NULL, working_dir TEXT NOT NULL,
    UNIQUE(project, working_dir)
);
CREATE TABLE session_dims (
    id INTEGER PRIMARY KEY,
    source_tool TEXT NOT NULL,
    device_id TEXT NOT NULL, device_name TEXT NOT NULL, device_os TEXT NOT NULL,
    terminal_id TEXT NOT NULL, terminal_device_id TEXT NOT NULL, terminal_name TEXT NOT NULL, terminal_kind TEXT NOT NULL,
    primary_model TEXT NOT NULL, models_json TEXT NOT NULL, status TEXT NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    UNIQUE(source_tool, device_id, device_name, device_os, terminal_id, terminal_device_id, terminal_name,
        terminal_kind, primary_model, models_json, status, capture_level)
);
CREATE TABLE request_dims (
    id INTEGER PRIMARY KEY,
    source_tool TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL,
    device_id TEXT NOT NULL, device_name TEXT NOT NULL, device_os TEXT NOT NULL,
    terminal_id TEXT NOT NULL, terminal_device_id TEXT NOT NULL, terminal_name TEXT NOT NULL, terminal_kind TEXT NOT NULL,
    status TEXT NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    UNIQUE(source_tool, provider, model, device_id, device_name, device_os, terminal_id, terminal_device_id,
        terminal_name, terminal_kind, status, capture_level)
);
-- pricing_snapshot_id 用空串表示没有快照:NULL 在 UNIQUE 里互不相等,会让同一组维度反复插入。
CREATE TABLE attempt_dims (
    id INTEGER PRIMARY KEY,
    source_tool TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL,
    billing_surface TEXT NOT NULL, region TEXT NOT NULL, tier TEXT NOT NULL,
    device_id TEXT NOT NULL, device_name TEXT NOT NULL, device_os TEXT NOT NULL,
    terminal_id TEXT NOT NULL, terminal_device_id TEXT NOT NULL, terminal_name TEXT NOT NULL, terminal_kind TEXT NOT NULL,
    attempt_number INTEGER NOT NULL, tool_calls INTEGER NOT NULL, status TEXT NOT NULL, http_status INTEGER NOT NULL,
    error TEXT NOT NULL,
    capture_level TEXT NOT NULL CHECK(capture_level IN ('session_only','request_inferred','request_reported','transport_full')),
    cost_covered INTEGER NOT NULL, cost_formula TEXT NOT NULL, cost_unknown_reason TEXT NOT NULL,
    pricing_snapshot_id TEXT NOT NULL, cost_source TEXT NOT NULL,
    UNIQUE(source_tool, provider, model, billing_surface, region, tier, device_id, device_name, device_os,
        terminal_id, terminal_device_id, terminal_name, terminal_kind, attempt_number, tool_calls, status, http_status,
        error, capture_level, cost_covered, cost_formula, cost_unknown_reason, pricing_snapshot_id, cost_source)
);

-- calls / calls_from / calls_to 由下面的触发器维护:前者是本会话的请求数,后两者圈住本会话
-- 全部调用行的时刻(只会放宽)。按会话取调用靠这个区间走时间主键,省掉一整个会话索引。
CREATE TABLE session_rows (
    n INTEGER PRIMARY KEY,
    uid INTEGER NOT NULL UNIQUE,
    native_id TEXT NOT NULL,
    parent_uid INTEGER,
    project INTEGER NOT NULL REFERENCES projects(id),
    dim INTEGER NOT NULL REFERENCES session_dims(id),
    message_count INTEGER NOT NULL, user_message_count INTEGER NOT NULL, active_seconds INTEGER NOT NULL,
    started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER,
    calls INTEGER NOT NULL DEFAULT 0, calls_from INTEGER, calls_to INTEGER
);
CREATE INDEX session_rows_started_idx ON session_rows(started_at);
CREATE INDEX session_rows_ended_idx ON session_rows(ended_at, uid);
CREATE INDEX session_rows_parent_idx ON session_rows(parent_uid) WHERE parent_uid IS NOT NULL;

-- ordinal=0 是请求行;attempt 的时刻、用量与请求一致时并在这一行,否则另占 ordinal>=1 的行。
-- attempt_uid 为空表示由请求推导出来的 attempt,对外编号是 'inferred:' 加请求编号。
CREATE TABLE calls (
    started_at INTEGER NOT NULL,
    uid INTEGER NOT NULL,
    ordinal INTEGER NOT NULL,
    session INTEGER,
    dim INTEGER,
    attempt_dim INTEGER,
    attempt_uid INTEGER,
    duration INTEGER NOT NULL,
    input_non_cached INTEGER, input_cache_read INTEGER, input_cache_write INTEGER,
    input_cache_write_5m INTEGER, input_cache_write_1h INTEGER, input_cache_write_unknown INTEGER,
    output_non_reasoning INTEGER, output_reasoning INTEGER,
    cost_micro_usd INTEGER,
    native_id TEXT,
    PRIMARY KEY(started_at, uid, ordinal),
    CHECK((ordinal=0) = (dim IS NOT NULL)),
    CHECK(ordinal=0 OR attempt_dim IS NOT NULL)
) WITHOUT ROWID;
CREATE UNIQUE INDEX calls_uid_idx ON calls(uid, ordinal);
CREATE UNIQUE INDEX calls_attempt_idx ON calls(attempt_uid) WHERE attempt_uid IS NOT NULL;

CREATE TRIGGER calls_session_ai AFTER INSERT ON calls WHEN new.session IS NOT NULL BEGIN
    UPDATE session_rows SET calls=calls+(new.ordinal=0),
        calls_from=MIN(COALESCE(calls_from, new.started_at), new.started_at),
        calls_to=MAX(COALESCE(calls_to, new.started_at), new.started_at)
    WHERE n=new.session;
END;
CREATE TRIGGER calls_session_ad AFTER DELETE ON calls WHEN old.session IS NOT NULL AND old.ordinal=0 BEGIN
    UPDATE session_rows SET calls=calls-1 WHERE n=old.session;
END;
CREATE TRIGGER calls_session_au AFTER UPDATE OF session, started_at, ordinal ON calls
WHEN old.session IS NOT new.session OR old.started_at<>new.started_at OR old.ordinal<>new.ordinal BEGIN
    UPDATE session_rows SET calls=calls-1 WHERE n=old.session AND old.ordinal=0;
    UPDATE session_rows SET calls=calls+(new.ordinal=0),
        calls_from=MIN(COALESCE(calls_from, new.started_at), new.started_at),
        calls_to=MAX(COALESCE(calls_to, new.started_at), new.started_at)
    WHERE n=new.session;
END;

-- 视图列与旧库同名。账本独有的列:session_row / request_count 给按会话的查询用;
-- attempt_uid 给按编号找 attempt 用(id 是表达式,没有索引可走);attempt_dim 给按维度筛选用。
-- 维度列写成标量子查询:没被引用的列不产生任何查找,视图也能整个展开进外层语句。
CREATE VIEW sessions AS SELECT
    s.uid AS id, s.native_id AS native_id, s.parent_uid AS parent_id,
    (SELECT p.project FROM projects p WHERE p.id=s.project) AS project,
    (SELECT p.working_dir FROM projects p WHERE p.id=s.project) AS working_dir,
    (SELECT d.source_tool FROM session_dims d WHERE d.id=s.dim) AS source_tool,
    (SELECT d.device_id FROM session_dims d WHERE d.id=s.dim) AS device_id,
    (SELECT d.device_name FROM session_dims d WHERE d.id=s.dim) AS device_name,
    (SELECT d.device_os FROM session_dims d WHERE d.id=s.dim) AS device_os,
    (SELECT d.terminal_id FROM session_dims d WHERE d.id=s.dim) AS terminal_id,
    (SELECT d.terminal_device_id FROM session_dims d WHERE d.id=s.dim) AS terminal_device_id,
    (SELECT d.terminal_name FROM session_dims d WHERE d.id=s.dim) AS terminal_name,
    (SELECT d.terminal_kind FROM session_dims d WHERE d.id=s.dim) AS terminal_kind,
    s.message_count AS message_count, s.user_message_count AS user_message_count, s.active_seconds AS active_seconds,
    (SELECT d.primary_model FROM session_dims d WHERE d.id=s.dim) AS primary_model,
    (SELECT d.models_json FROM session_dims d WHERE d.id=s.dim) AS models_json,
    (SELECT d.status FROM session_dims d WHERE d.id=s.dim) AS status,
    (SELECT d.capture_level FROM session_dims d WHERE d.id=s.dim) AS capture_level,
    s.started_at AS started_at, s.ended_at AS ended_at,
    s.input_non_cached AS input_non_cached, s.input_cache_read AS input_cache_read,
    s.input_cache_write AS input_cache_write, s.input_cache_write_5m AS input_cache_write_5m,
    s.input_cache_write_1h AS input_cache_write_1h, s.input_cache_write_unknown AS input_cache_write_unknown,
    s.output_non_reasoning AS output_non_reasoning, s.output_reasoning AS output_reasoning,
    s.n AS session_row, s.calls AS request_count
FROM session_rows s;

CREATE VIEW session_edges AS SELECT
    child.parent_uid AS parent_id, child.uid AS child_id, 'parent' AS relation
FROM session_rows child
WHERE child.parent_uid IS NOT NULL AND EXISTS(SELECT 1 FROM session_rows parent WHERE parent.uid=child.parent_uid);

CREATE VIEW logical_requests AS SELECT
    c.uid AS id, (SELECT s.uid FROM session_rows s WHERE s.n=c.session) AS session_id,
    (SELECT d.source_tool FROM request_dims d WHERE d.id=c.dim) AS source_tool,
    COALESCE(c.native_id, '') AS native_id,
    (SELECT d.provider FROM request_dims d WHERE d.id=c.dim) AS provider,
    (SELECT d.model FROM request_dims d WHERE d.id=c.dim) AS model,
    (SELECT d.device_id FROM request_dims d WHERE d.id=c.dim) AS device_id,
    (SELECT d.device_name FROM request_dims d WHERE d.id=c.dim) AS device_name,
    (SELECT d.device_os FROM request_dims d WHERE d.id=c.dim) AS device_os,
    (SELECT d.terminal_id FROM request_dims d WHERE d.id=c.dim) AS terminal_id,
    (SELECT d.terminal_device_id FROM request_dims d WHERE d.id=c.dim) AS terminal_device_id,
    (SELECT d.terminal_name FROM request_dims d WHERE d.id=c.dim) AS terminal_name,
    (SELECT d.terminal_kind FROM request_dims d WHERE d.id=c.dim) AS terminal_kind,
    (SELECT d.status FROM request_dims d WHERE d.id=c.dim) AS status,
    (SELECT d.capture_level FROM request_dims d WHERE d.id=c.dim) AS capture_level,
    c.started_at AS started_at, c.started_at+c.duration AS ended_at,
    c.input_non_cached AS input_non_cached, c.input_cache_read AS input_cache_read,
    c.input_cache_write AS input_cache_write, c.input_cache_write_5m AS input_cache_write_5m,
    c.input_cache_write_1h AS input_cache_write_1h, c.input_cache_write_unknown AS input_cache_write_unknown,
    c.output_non_reasoning AS output_non_reasoning, c.output_reasoning AS output_reasoning,
    c.session AS session_row
FROM calls c WHERE c.ordinal=0;

CREATE VIEW network_attempts AS SELECT
    COALESCE(c.attempt_uid, 'inferred:'||c.uid) AS id, c.attempt_uid AS attempt_uid, c.uid AS request_id,
    (SELECT d.source_tool FROM attempt_dims d WHERE d.id=c.attempt_dim) AS source_tool,
    (SELECT d.provider FROM attempt_dims d WHERE d.id=c.attempt_dim) AS provider,
    (SELECT d.model FROM attempt_dims d WHERE d.id=c.attempt_dim) AS model,
    (SELECT d.billing_surface FROM attempt_dims d WHERE d.id=c.attempt_dim) AS billing_surface,
    (SELECT d.region FROM attempt_dims d WHERE d.id=c.attempt_dim) AS region,
    (SELECT d.tier FROM attempt_dims d WHERE d.id=c.attempt_dim) AS tier,
    (SELECT d.device_id FROM attempt_dims d WHERE d.id=c.attempt_dim) AS device_id,
    (SELECT d.device_name FROM attempt_dims d WHERE d.id=c.attempt_dim) AS device_name,
    (SELECT d.device_os FROM attempt_dims d WHERE d.id=c.attempt_dim) AS device_os,
    (SELECT d.terminal_id FROM attempt_dims d WHERE d.id=c.attempt_dim) AS terminal_id,
    (SELECT d.terminal_device_id FROM attempt_dims d WHERE d.id=c.attempt_dim) AS terminal_device_id,
    (SELECT d.terminal_name FROM attempt_dims d WHERE d.id=c.attempt_dim) AS terminal_name,
    (SELECT d.terminal_kind FROM attempt_dims d WHERE d.id=c.attempt_dim) AS terminal_kind,
    (SELECT d.attempt_number FROM attempt_dims d WHERE d.id=c.attempt_dim) AS attempt_number,
    (SELECT d.tool_calls FROM attempt_dims d WHERE d.id=c.attempt_dim) AS tool_calls,
    (SELECT d.status FROM attempt_dims d WHERE d.id=c.attempt_dim) AS status,
    (SELECT d.http_status FROM attempt_dims d WHERE d.id=c.attempt_dim) AS http_status,
    (SELECT d.error FROM attempt_dims d WHERE d.id=c.attempt_dim) AS error,
    (SELECT d.capture_level FROM attempt_dims d WHERE d.id=c.attempt_dim) AS capture_level,
    c.started_at AS started_at, c.started_at+c.duration AS ended_at,
    c.input_non_cached AS input_non_cached, c.input_cache_read AS input_cache_read,
    c.input_cache_write AS input_cache_write, c.input_cache_write_5m AS input_cache_write_5m,
    c.input_cache_write_1h AS input_cache_write_1h, c.input_cache_write_unknown AS input_cache_write_unknown,
    c.output_non_reasoning AS output_non_reasoning, c.output_reasoning AS output_reasoning,
    c.cost_micro_usd AS cost_micro_usd,
    (SELECT d.cost_covered FROM attempt_dims d WHERE d.id=c.attempt_dim) AS cost_covered,
    (SELECT d.cost_formula FROM attempt_dims d WHERE d.id=c.attempt_dim) AS cost_formula,
    (SELECT d.cost_unknown_reason FROM attempt_dims d WHERE d.id=c.attempt_dim) AS cost_unknown_reason,
    (SELECT NULLIF(d.pricing_snapshot_id, '') FROM attempt_dims d WHERE d.id=c.attempt_dim) AS pricing_snapshot_id,
    (SELECT d.cost_source FROM attempt_dims d WHERE d.id=c.attempt_dim) AS cost_source,
    c.session AS session_row, c.attempt_dim AS attempt_dim
FROM calls c WHERE c.attempt_dim IS NOT NULL;
