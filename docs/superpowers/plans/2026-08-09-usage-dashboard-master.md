# CursorHub 本地用量 Dashboard 总实施计划

> **执行方式：** Codex 使用 `superpowers:executing-plans` 逐项执行；Claude 可使用 `superpowers:subagent-driven-development`。每个任务先 TDD，再做独立 spec review 和 code-quality review。三个 Phase 都属于 V1，不删减范围。

**目标：** 在 CursorHub 内交付本地历史采集、Session parity、请求级事实库、Dashboard/检索/设置，以及 UI 退出后持续工作的 Relay + OTel 实时采集。

**详细计划：**

- Phase 1：`docs/superpowers/plans/2026-08-09-usage-phase1-data.md`
- Phase 2：`docs/superpowers/plans/2026-08-09-usage-phase2-ui.md`
- Phase 3：`docs/superpowers/plans/2026-08-09-usage-phase3-realtime.md`
- 产品/技术真源：`docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md`

## 固定契约

1. `usage.IngestBatch` 含 Sessions/Requests/Attempts/Events/Artifacts/Observations/Checkpoint；`store.Store.Ingest` 是唯一事实写边界，仅 complete batch 与 transaction commit 推进 cursor。
2. Phase 1 独占 agent runner/installer/leader/query+event IPC/Wails bridge 与 scheduler；start立即scan、默认30m，mode-aware single-flight 不吞 `rebuild_index`。注册名固定 macOS `com.cursorhub.usage-agent`、Windows `\\CursorHub\\UsageAgent`。Phase 3 只补 updater/uninstall/orphan cleanup。
3. 所有 CursorHub 自有 Usage 文件都由 `internal/appdata` 的 getter 生成，并位于 `appdata.UsageDataRootPath()` 下；业务包禁止拼接应用根路径或 Usage 相对路径。LaunchAgents/Task Scheduler 的系统注册位置不是 Usage 数据文件。
4. agent 是 SQLite/CAS 唯一 writer；Wails 仅走认证 IPC。两种 Wails event 只是 best-effort invalidation，Emit bool 不是 delivery ack；bridge cursor 支撑重放，UI 按 BigInt cursor 去重/collapse，并在 mount/reconnect full query 补回错过更新。
5. Wails API 固定为 16 个：原 13 个查询/设置方法，加 `SetUsageAgentEnabled`、`SetUsageOTelEnabled`、`CheckUsagePriceCatalogUpdate`。Phase 1 Task 11 后立即生成 bindings；Phase 2 静态导入生成模块并以 dependency injection 跑 Node tests。
6. `usage_buckets` identity 包含 `timezone + aggregation_version`；首次查询新时区懒构建缓存，ingest 重建所有已缓存时区的受影响范围。Bucket drawer 同时查询并显示 Sessions 与 Requests。
7. Relay 只暴露只读采集状态；Sources 仅 Claude Code/Codex 有开关。agent 停止或卸载时，Wails bridge 必须可在本地直接重新安装，不依赖已停止的 IPC。

## 串并行顺序

1. **核心契约与安全目录** → domain DTO、`request_inferred`、device/terminal、owner-only Usage subtree。
2. **存储内核** → schema/index/EXPLAIN gates、SQLite transaction、CAS、FTS、scan/health/gap facts、时区 bucket cache。
3. **历史与价格** → 价格快照、费用/Session 聚合、Claude/Codex/legacy collectors、parity/recovery gate。
4. **agent/query API** → Phase 1 独占 lifecycle/installer/leader/IPC/event cursor/16-method bridge；生成 Wails bindings。
5. **产品 UI** → generated binding API、state/router/nav、页头动作与排行、Dashboard、Sessions/Requests/Bucket、六标签详情、设置、i18n。
6. **实时基础** → `ProducerID + Sequence + EnvelopeID`、Relay `TrySubmit` 内存队列、后台 capture spool、OTLP durable capture；capture 与 fan-out 使用独立 schema/目录。
7. **生命周期收尾** → Phase 3 updater/app uninstall/orphan cleanup、portable ZIP 的 Settings cleanup、NSIS 附加 cleanup。
8. **实时来源** → 单 listener HTTP/1+h2c gRPC receiver、fan-out、reversible overlay/raw-body、Relay 四阶段/SSE/WS/provider usage/entity bytes。
9. **全局验收** → parity、race/build/test、Windows compile、Wails desktop smoke、独立最终 review 与修复回归。

共享 schema、domain type、bridge contract、router 入口、配置 overlay 和 updater 串行修改；只对目录互斥的 collectors、前端组件与测试夹具并行。

## 关键实现约束

- 事实保存 UTC；时区只影响派生 bucket/day/heatmap，缓存版本必须显式。
- Session identity 为 `source_tool + native_session_id`；fork/subagent 独立且保留 parent edge，父 replay token 不重复。
- Token 分量互斥；费用按 billable attempt 固化官方价格快照，再汇总 request/session/bucket；未知价为 `null`。
- raw 保存 entity 原字节；Relay 关闭自动解压，另行解码供下游转换。SQLite 只存索引/引用，gzip CAS 可逐字节恢复。
- Relay 请求 goroutine 只执行 owned-envelope 的非阻塞 `TrySubmit`；队列满登记 exact gap，fsync 前 crash 以 durable/reserved watermarks 报 conservative range。后台 capture-spool 与 fan-out retry WAL 相互隔离。
- Backfill 每批读取前校验 `ceil(estimatedNewBytes×1.25)`；低空间只暂停 backfill并给 recoverable action，recent/live继续，空间恢复后续跑。
- Relay/OTel config 必须由单 composer 三方合并独立 layers，保留 unowned live edits；raw watcher 用 Unix openat no-follow / Windows handle-relative reparse rejection，不能只做 lexical path check。
- 列表不读取大 Blob；只有请求详情“原始数据”在用户动作后按需加载。
- 不扩写旧 `history/usage.json`；它只做只读 legacy import。
- 每函数不超过 50 行、每文件不超过 300 行、模板不写裸 hex/`rounded-*`。

## 分段质量门禁

1. 测试先失败且原因正确，再最小实现通过。
2. spec reviewer 确认无缺失/越界后，code-quality reviewer 才开始。
3. reviewer 问题由原 implementer 修复并复审，不延迟到最后。
4. 每段运行定向 tests 与 `git diff --check`；共享 contract 变化后重跑所有依赖包。

## 最终验证

```bash
export PATH="$(go env GOPATH)/bin:$PATH"
wails3 generate bindings -f '' -clean=true
(cd frontend && npm run build)
go test -race ./internal/usage/... ./internal/backend/relay ./internal/client ./internal/updater
go build ./... && go test ./...
(cd frontend && node --import ./tests/wailsSetup.mjs --test tests/*.test.mjs)
git diff --check
```

另外执行：冻结 fixture ID 对账、无变化增量扫描、崩溃恢复、bucket 多时区重建与 `EXPLAIN QUERY PLAN`、event cursor 断线续传、OTLP 单 listener 协议矩阵、Relay fail-open/SSE/WS/entity 字节等价、overlay 全顺序逐字节恢复、macOS lifecycle、Windows compile/Task XML、portable/NSIS cleanup 与 Wails desktop smoke。

## 完成定义

- 同一冻结快照下 Claude/Codex canonical Session ID 集合与 Vibe parser 一致，差异均可分类解释。
- Dashboard、列表、Bucket drawer 与导出使用同一 filter，未知价格、capture level、collector health 与 gap 可见。
- Relay/OTel/transcript 对同一请求只聚合一次，所有 observation/raw provenance 仍可查。
- UI 完全退出后 agent 继续运行；更新/卸载可停止并恢复 agent/overlay，Usage 数据默认保留。
- 独立最终 code review 的所有 P0/P1/P2 均修复并完成回归。
