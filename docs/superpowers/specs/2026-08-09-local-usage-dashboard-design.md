# CursorHub 本地用量 Dashboard 产品与技术方案

日期：2026-08-09
状态：产品决策已确认，实施中
范围：V1 产品与技术契约

## 0. 结论

CursorHub 可以达到 Vibe Usage 的 Session 覆盖，并在请求级追踪、离线查询、原始证据、费用解释和采集健康度上超过它。

截图中的 `8,392 sessions` 不是服务端容量或产品上限，而是当时本机日志中可解析的 Session 数。对当前机器只读复跑 vibe-usage 0.10.7 parser，得到：

| 来源 | 截图快照 | 当前本机快照 |
|---|---:|---:|
| Claude Code | 5,640 | 5,709 |
| Codex | 2,752 | 2,789 |
| 合计 | 8,392 | 8,498 |

当前动态快照比截图净增 106 条；新增、移动、删除和 parser 状态的具体影响需在冻结快照后分类。CursorHub 的验收不能硬编码 `8,392`，而要对比同一快照的 canonical Session ID 集合。

截图中来源行的 bucket 合计为 6,071，而服务端显示已同步 5,382；公开客户端能报告 dropped/protected 状态，但服务端数据库、最终转换与查询逻辑未开源。因此本方案追平公开的 30 分钟聚合语义，以可重建的本地事实为准，不对差额作单一归因。

## 1. 产品定位与目标

**定位：本地优先的 AI 编程用量与请求审计中心。**

1. 从 Claude Code、Codex 和 CursorHub Relay 恢复并持续采集本机历史。
2. 统一展示 Token、费用、Session、逻辑请求、尝试、活跃时间和错误指标。
3. 任何聚合均可下钻到 Session、请求、尝试、流事件和原始载荷。
4. 数据、搜索、价格快照和导出均在本机工作，不依赖 VibeCafé 或其他云端服务。
5. 采集失败不影响 AI 工具请求；Dashboard 明确显示缺口、完整度与最后成功时间。

### 非目标

- 不做云同步、社区分享、成就、促销或排行榜。
- 不把估算费用冒充供应商账单或套餐实际扣费。
- 历史日志只展示当时已经记录的字段；完整 HTTP headers、认证值和原始流帧来自接管后的 Relay。
- V1 不支持 Linux；先支持 macOS 与 Windows。

## 2. 相比 Vibe Usage 的能力边界

| 能力 | Vibe Usage 公开实现 | CursorHub V1 |
|---|---|---|
| 历史 Session | Claude/Codex 多目录扫描与去重 | 语义等价移植，并加入 checkpoint、诊断和父子关系 |
| 聚合 | 30 分钟 bucket + Session | Request → Session → Bucket 三层，可重建 |
| 请求明细 | 开源客户端未提供 | 逻辑请求、网络尝试、工具、流、raw、费用六类证据 |
| 实时采集 | daemon 定时解析并上传 | Relay 实时 + OTel 实时 + 每 30 分钟历史补扫 |
| 数据解释 | 服务端 DB/价格/费用闭源 | 价格版本、公式、来源和去重过程全部可查 |
| 本地使用 | 聚合后依赖服务端 Dashboard | SQLite、Blob、FTS、Dashboard、导出全部离线 |

超越的关键不是显示一个更大的 Session 数，而是让每个数字都有来源、覆盖等级、去重证据和可下钻事实。

## 3. 信息架构与 Dashboard

主导航新增一个 `用量` Tab；页内使用 `总览 / Sessions / Requests` 三个视图。`用量设置` 是二级页面，不占用新的主导航编号。

```text
用量
├─ 总览：KPI、趋势、热力图、排行、覆盖健康度
├─ Sessions：会话列表、父子关系、会话时间线
├─ Requests：全量请求检索、状态与成本分析
└─ 用量设置：来源、OTel、价格、存储、同步与诊断
```

### 3.1 总览布局

最大程度参考 Vibe Usage 的信息密度、筛选习惯与视觉语言（圆角卡片、胶囊筛选、彩色关键数值），使用 CursorHub 自己的 paper/ink 变量与 `font-num`，不复制 VibeCafé 的品牌元素（logo、品牌色值、文案）。2026-08-12 用户决定推翻原「方角、不复制视觉」的约束，见 `docs/superpowers/plans/2026-08-12-usage-dashboard-vibe-alignment.md`。

1. 页头：`导出 / 用量设置 / 同步数据`；同步只表示本地扫描与索引，不触网。
2. 固定筛选：今天、24H、7D、30D、90D、自定义；工具、模型、项目、终端、捕获等级。
3. KPI 第一组：预估费用、总 Token、输入、输出、缓存。
4. KPI 第二组可切换：活动视图显示活跃时长、总时长、Sessions、总消息、用户消息；请求视图显示逻辑请求、尝试、错误、重试、P95 延迟。
5. 图表：每日趋势、分时活跃热力图、工具/模型/项目排行；所有图表点击后保留筛选并下钻。

`总 Token` 明确定义为所有已知互斥 token 分量之和；同时单列 non-cached input、cache read、cache write、output 和 reasoning，避免复用 Vibe 客户端中含义不一致的 `totalTokens` 名称。

### 3.2 指标口径

| 指标 | 定义 |
|---|---|
| Sessions | 时间窗内有活动的 canonical Session 数，不从 bucket 反推 |
| 逻辑请求 | 去重后的模型调用数；其 retries/provider attempts 不重复增加请求数 |
| 尝试 | 实际发出的网络 attempt 数，包含失败、重试和 provider 切换 |
| 总 Token | 所有已知互斥 token 分量之和；缺失分量单独标记，不按 0 猜测 |
| 活跃时长 | 每轮首个 assistant 事件到下一 user 前最后 assistant 事件的区间和 |
| 总时长 | Session 首事件到末事件的 wall-clock span |
| 预估费用 | 所有已定价 billable attempts 的官方 API 等价费用；同时显示价格覆盖率 |
| 覆盖率 | `成功解析对象 / 当前可发现对象`，按来源和 capture level 展示 |
| 新鲜度 | 当前时间减去该来源最后成功采集时间 |

全部事实存 UTC；30 分钟 bucket、日界线和热力图按用户选择的时区生成，默认使用系统时区，切换时区可重建派生聚合。

### 3.3 下钻路径

```text
Dashboard 指标或图表
  → 30 分钟 Bucket 抽屉
  → Session / Request 列表
  → Request 全页面
  → 概览 | 对话 | 工具 | 流事件 | 原始数据 | 费用
```

- 历史来源只有 Session 或聚合时，保留列表项并标记 `session_only`，不伪造请求详情。
- 请求页按需读取大 Blob；列表查询不加载原始 payload。
- 全文搜索覆盖 prompt、response、tool、header、error 与 raw JSON；二进制只索引名称、类型和 hash。
- 项目名、设备名、原始路径、headers 和认证信息保持原样，不做隐藏或脱敏。

## 4. 已确认的采集行为

| 项目 | 结论 |
|---|---|
| 默认状态 | Relay 状态始终采集且只读；Claude Code、Codex 默认启用，用户可分别关闭 |
| 首次扫描 | 导入全部历史；先完成最近 90 天，再后台回填更早记录 |
| 定时机制 | Relay 实时；启动、每 30 分钟、手动触发历史扫描 |
| OTel | 默认启用并自动配置本地 receiver |
| 后台运行 | 默认安装并启用 per-user usage agent，UI 退出后继续采集 |
| 停用来源 | 停止后续采集，保留已导入历史 |
| 保存范围 | prompt、response、tools、reasoning、headers、认证、流事件与 raw payload 全部保存 |
| 保留期限 | 永久；仅用户手动删除 |
| 删除语义 | 删除事实/FTS、重算聚合、递减 CAS 引用并 GC；源日志不变，tombstone 只留 identity hash |
| 设备范围 | 当前设备；无云同步、device code 或浏览器审批 |

自动配置 OTel 前保存可恢复快照；已有 exporter 时按原 HTTP/gRPC transport fan-out 原事件，隔离失败并防循环。关闭 OTel 时恢复原配置；CursorHub 额外生成的 raw body 只留本机。

## 5. 捕获完整度

每条 Session、Request 和 Artifact 都携带 `capture_level` 与 provenance：

| 等级 | 能得到什么 | 得不到什么 |
|---|---|---|
| `session_only` | 历史会话、消息、工具、可用 token 与时序 | 日志未记录的网络数据 |
| `request_inferred` | 从 transcript/usage 事件重建的请求 | 完整 wire headers 与逐帧流 |
| `request_reported` | 官方 OTel event/span/usage，及可关联的 Claude raw body 文件 | 完整 headers/auth；Codex 不提供完整 raw body |
| `transport_full` | 经 CursorHub Relay 的 headers、auth、body、SSE/WS、响应与尝试 | 接管前的历史网络数据 |

OTLP 中的 `otel_event` 与 `OTEL_LOG_RAW_API_BODIES` 生成的 `claude_raw_api_body` 是两种 observation，按 request-id、session 和时间窗口关联；raw body 文件并不经过 OTLP receiver，extended thinking 仍由工具侧处理。Codex OTel 主要提供请求和 SSE/WebSocket 语义事件。只有经过 Relay 的未来请求具备 transport_full。

## 6. 事实模型与去重

### 6.1 核心实体

| 实体 | 关键语义 |
|---|---|
| `sessions` | 唯一键 `source_tool + native_session_id`；保存项目、起止、父会话、状态和覆盖度 |
| `logical_requests` | 用户视角的一次模型调用；进行中、成功、失败、取消均保留 |
| `network_attempts` | 请求的重试/切换尝试；请求数算一次，费用累加所有可计费尝试 |
| `stream_events` / `tool_events` | 有序事件、时间、类型、Blob 引用 |
| `observations` | Relay、OTel、transcript 对同一事实的独立来源与证据 |
| `usage_buckets` | 30 分钟派生聚合；可从请求和 Session 重建 |
| `raw_artifacts` | headers、body、SSE/WS、JSONL 行和附件的内容寻址对象 |
| `collector_cursors` / `tombstones` | 增量读取状态与用户删除记忆 |

### 6.2 归一化优先级

1. Relay 优先提供 transport bytes、headers、网络状态和尝试时序。
2. Token 按 upstream reported usage → OTel usage → transcript derived 选字段级最佳证据。
3. 原生 transcript 优先提供 Session identity、父子关系、对话和工具语义。
4. 冲突值连同置信度全部保留；同一事实只聚合一次，raw observation 全部保留。
5. internal/compaction/subagent/system/background 请求不排除，按原始类型展示。

请求匹配优先使用原生 request/trace/span ID，其次使用 session、时间、模型、token 与内容 fingerprint。无法可靠匹配时保留两条并标记待诊断，不静默合并。

### 6.3 Session parity 语义

- Claude：扫描默认目录、`CLAUDE_CONFIG_DIR`、profiles、transcripts 与 Desktop/Cowork roots；同 ID 多副本选更完整版本，assistant UUID token 只计一次。
- Codex：扫描 `sessions` 与 `archived_sessions`；同 ID 选更完整副本，保留 fork/subagent Session，并记录 parent edge；复制的父历史 token 不再计入 child。
- 文件使用 identity、size、mtime、offset、tail hash 与 parser version 做 checkpoint；append 只读完整新行。
- scanner 为 `partial/skipped` 时不推进清理游标，不把暂时不可读的历史误删。

## 7. 本地存储与后台架构

```mermaid
flowchart LR
  H["Claude / Codex 历史"] --> A["cursorhub-usage-agent"]
  R["CursorHub Relay"] --> A
  O["本地 OTLP Receiver"] --> A
  A --> N["归一化与去重"]
  N --> S["SQLite WAL + FTS5"]
  N --> B["压缩 Content-addressed Blob Store"]
  S --> W["Wails UsageService"]
  B --> W
  W --> U["Usage Dashboard"]
```

- usage agent 是唯一 writer；Wails 通过本地 IPC 查询和触发扫描，避免 UI 生命周期控制采集。
- agent 为每个变更分配持久 event cursor；Wails 进程通过可续传 IPC event stream 接收，再将 `usage:updated / usage:scan-progress` 作为 best-effort 失效通知转发。UI 断线重连后主动刷新当前 pane，不把 JavaScript 事件投递当作精确回放，也不直接连接数据库。
- macOS 以 LaunchAgent、Windows 以当前用户的 Task Scheduler job 托管，安装、状态与卸载均由“用量设置”管理。
- SQLite 保存可筛选事实、聚合、价格快照、全文索引和 Blob 引用；Blob Store 保存可逐字节恢复的完整原文。
- Blob 写入使用临时文件、fsync、SHA-256、原子 rename，再在 SQLite 事务中提交引用和 cursor。
- macOS 使用 owner-only、no-follow 与目录 `0700`/文件 `0600`；Windows 使用当前用户专属 DACL。规则覆盖 DB/WAL/SHM、FTS、Blob/tmp/export 和本地 IPC；不加密。
- OTLP receiver 在 durable spool 成功后才确认；Relay 请求线程只做非阻塞 `TrySubmit`，后台 worker 写独立 capture spool，队列饱和时立即 fail-open 并登记不可恢复 gap。capture 与 fan-out 使用不同 record schema/目录；每条 envelope 以持久 `producer_id + sequence + envelope_id` 去重。
- OTLP HTTP/1 与 h2c gRPC 共用一个 loopback listener，通过 protocol/content-type mux 分流；fan-out 使用独立 retry WAL，失败不改变本地接收结果。

当前四类目录合计约 8.87 GB 原始 JSONL、约 147 万事件候选；64 个分层 gzip 样本的存储率约 32.5%。Blob 暂估 3–5 GB，全量文本 FTS 暂估额外 3–12 GB 以上。首次导入按 `预计新增空间 × 1.25` 检查，本机建议预留 20 GB；低空间暂停 backfill，实时流量按 spool/gap 规则处理。

## 8. 官方价格与费用

价格只使用官方 provider 的公开 API list price；用户不能输入任意单价，只能把别名映射到一个官方模型。

1. 内置 versioned price catalog：provider、billing surface、region、tier、model、有效期、币种、输入/输出/cache/reasoning/tool 单价、官方来源 URL。
2. 用户手动点击“检查价格表更新”；不做后台自动联网更新。
3. Request 入库时固化 `pricing_snapshot_id`、模型映射、token 分量与计算结果；历史费用不随目录更新改写。
4. 可临时切换“按当前官方价查看”，但不覆盖原估算。
5. 未知模型费用为 `null` 而不是 `$0`；总览显示已定价 token 覆盖率和未知模型列表。

Canonical token 必须互斥：OpenAI 将 total input 拆为 non-cached/cache-read、total output 拆为 non-reasoning/reasoning；Anthropic 将 input 拆为 non-cached/cache-read/cache-write。只有拆分后的分量参与总量与费用，禁止重复相加。

费用必须先按 attempt 计算，再汇总到 request/session/bucket；cache、长上下文、region、tier 和独立工具费不能在 30 天总量上一次套价。Reasoning 已包含在输出计费时不得重复加价。

## 9. 用量设置

设置页分为五区：

1. **来源**：Relay 采集状态只读；Claude Code、Codex 提供开关；自动发现和自定义多个 roots；最后成功、发现、导入、去重、跳过数。
2. **OTel**：默认开启、receiver 状态、原 exporter fan-out 状态、最近事件与失败队列。
3. **模型价格**：catalog 版本、手动更新、官方模型 alias 映射、未知价格队列。
4. **存储与数据**：目录、数据库/Blob/FTS 容量、导出、定向删除、重建索引。
5. **诊断**：parser 版本、partial/unparsed 文件、数据缺口、完整度、重新扫描。

## 10. CursorHub 集成落点

以多客户端 relay worktree 合入后的代码为实现基线：

- Go：新增 `internal/usage/{collector,store,aggregate,pricing,agent,service,realtime,otel,overlay}` 与独立 `bridge.UsageService`。
- Relay：分别保存转换前 client request、鉴权注入后的 upstream request、upstream response 与 downstream response；SSE/WS 同时保存 handshake、raw frame/event 和解析事件，流式直通不变。
- Wails：注册 UsageService 和 `usage:updated / usage:scan-progress` 事件；不扩写现有首页 Metrics DTO。
- UsageService 在原查询方法外显式提供 agent 启停、OTel 启停和手动检查官方价格目录更新；agent 已停止时由 Wails 进程本地 installer 执行重新安装，不依赖已停止的 IPC。
- Vue：新增 `UsageDashboard`、`UsageSettings`、Session/Request Explorer 与独立 `usageState`。
- 数据：新事实库不继续扩展现有 `history/usage.json`；旧文件只作为一次性 legacy import 来源。

Provider/Model 仍以现有 `Config.Providers` 为权威；Usage 只读其身份用于归一化和计价，不改写 Provider 配置。

## 11. 三阶段 V1 交付

三个阶段都是正式 V1 的组成部分，不是删减范围。

### Phase 1：数据基础与 Session parity

- usage agent、SQLite/Blob/FTS、价格快照、Claude/Codex/legacy collectors。
- 先导入最近 90 天，再全历史 backfill；展示实时进度和覆盖率。
- 建立 duplicate、archive、fork/subagent、半行、损坏文件、重启恢复 golden fixtures。

### Phase 2：Dashboard 与明细产品

- 总览、Sessions、Requests、Bucket 抽屉、六标签请求详情、全文搜索、导出和设置。
- 费用、Token、Session、Request、图表、列表与导出的筛选口径一致。
- 访问大 raw payload 不阻塞列表；实时显示首次回填进度。

### Phase 3：实时 Relay 与 OTel

- Relay 请求/尝试/headers/auth/body/SSE/WS 全量记录。
- 本地 OTLP receiver、Claude raw-body 文件观察器、原 exporter fan-out、实时状态、spool recovery 与不可恢复 gap 报告。
- 同一请求被 Relay/OTel/transcript 同时观察时只聚合一次，并保留三份 provenance。

## 12. 验收门槛

### Parity gate

1. 对冻结快照，CursorHub 与 vibe-usage 的 Claude/Codex logical Session ID 集合一致；当前动态基线为 `5,709 + 2,789 = 8,498`。
2. 重扫无变更时：0 新 Session、0 重复 token、0 未变化文件全量重解析；允许 metadata、bounded header/tail 与周期抽样审计。
3. live → archive、同 ID 多 roots、Claude duplicate UUID 最终各只计一次。
4. fork/subagent 仍作为独立 Session 可查，父历史 token 只计一次，并可查看 parent edge。
5. Dashboard 总数、列表、Bucket 抽屉和导出结果一致；partial/unparsed 独立显示。

### 性能与可靠性 gate

- 以有 checksum 的 8,392 Sessions、约 147 万事件、8.87 GB JSONL fixture 做基线；生成脚本与报告入库，固定硬件、OS、电源、冷热缓存、并发和 5 次测量方法，全量冷导入目标 ≤15 分钟。
- 无变化扫描目标 ≤10 秒；30/90 天 Dashboard p95 ≤100 ms；Session 列表 p95 ≤150 ms；FTS 前 50 条 p95 ≤300 ms。
- 任意 Blob write、DB transaction、cursor update 位置崩溃后可安全恢复，无悬空引用或重复事实。
- Relay/OTel 存储失败不影响模型请求；Settings 能看到失败时间、影响范围与恢复结果。
- macOS 与 Windows 均通过权限/DACL、WAL/SHM、IPC、长路径、文件锁、重启、后台运行和删除回归测试。

## 13. 主要风险与处理

| 风险 | 处理 |
|---|---|
| 工具日志格式漂移 | 每个 collector 独立 parser version、fixture 和兼容诊断 |
| Session/Request 重复 | canonical identity + observation provenance + 可审计合并结果 |
| 永久 raw/FTS 膨胀 | 压缩 CAS、后台索引、容量预估与用户手动定向删除 |
| 首扫影响 UI | agent 后台分批提交；最近 90 天先可用，完整历史渐进回填 |
| 实时采集增加延迟 | 流式 tee + 有界异步写；fail-open 并显示 gap |

## 14. 开源研究依据

- vibe-usage 30 分钟 bucket 与 Session：`~/codes/vibe-usage/src/parsers/index.js`
- Claude roots、完整副本选择和 UUID 去重：`~/codes/vibe-usage/src/parsers/claude-code.js`
- Codex live/archive、fork/subagent replay 去重与 cache：`~/codes/vibe-usage/src/parsers/codex.js`
- Vibe 的 state diff 与成功后提交：`~/codes/vibe-usage/src/state.js`、`~/codes/vibe-usage/src/sync.js`
- Vibe CLI 只消费服务端 `estimatedCost`：`~/codes/vibe-usage/src/summary.js`
- Claude Code OTel/raw body：[官方 monitoring 文档](https://code.claude.com/docs/en/monitoring-usage)
- Codex OTel 与 custom provider：[官方配置文档](https://developers.openai.com/codex/config-advanced/)

服务端数据库、模型价格表、费用公式、Dashboard 查询与最终 bucket 治理未开源；CursorHub 需要按上述透明契约自行实现。
