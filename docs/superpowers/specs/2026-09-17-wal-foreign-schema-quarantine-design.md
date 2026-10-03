# WAL 外来 schema 隔离与用量捕获降级启动

- 日期：2026-09-17
- 状态：设计已逐节确认，待 spec 审阅
- 范围决定（负责人已选）：WAL 通用隔离 + 健康字段 + 降级启动；**不做 UI**
- 上限决定（负责人已选）：隔离区单独上限，超限删最旧

## 1. 问题

`~/.vibeone/data/usage/capture-spool/` 残留一组用改名前 schema 写入的文件：

| 文件 | 大小 | 帧 | schema 分布 | 待投递 |
|---|---|---|---|---|
| `00000000000000000239.wal` | 4,075,295B | 193 | 全部为同一个外来 schema | — |
| `00000000000000017456.state` | 127,586B | 581（reset 1 / seal 1 / reserve·put·ack 各 193） | 全部为同一个外来 schema + `/state-v1` | 0（全部已 ack） |

当前代码在 schema 不匹配时 fail-closed：

1. `openSecureSegmentWAL` → `recover()` 读段，首帧 `ErrSchemaMismatch`，`wal_segment.go:38` 原样返回；`wal_segment.go:64` 把它排除在坏尾隔离之外。只挪走 `.wal` 也没用：`wal_index.go:157-164` 读 `.state` 同样致命。
2. 同一个 capture spool 有 4 个打开方，全部失败：
   - 桌面 relay 的 gap sink（`usage_desktop_resources.go:81-83`，每次写 gap 开关一次）；
   - relay worker hook（`relay_realtime_hook.go:53-58, 92`）；
   - 进程内用量运行时的 `RealtimeHook`（`realtime_hook.go:115-139`）；
   - 每一代 OTel runtime（`usage_agent_otel.go:91`）。
3. 后果：
   - `RealtimeHook` 打开失败 → `startComponents` 整体中止（`agent/runner.go:155-160`）→ **整个用量页不可用**，OTel 捕获同样失效；
   - relay restart gap 写不进（`vibeone-relay.json` 中 reserved_high > durably_spooled）→ `newDesktopUsage` fail-open，observer 为 nil，relay 捕获静默失效；
   - 日志：「用量捕获启动失败」丢了 cause（`runner_usage.go:31-32`），OTel 降级启动也丢了 cause。
4. 现状：HEAD 的 `captureSchema` 仍是旧字符串，新 schema 只在未提交工作区；本机 `app.log` 中相关报错 0 条，`vibeone-relay.json.lock` 从未创建。故障是潜伏的，工作区构建下次启动必然触发。

「schema 不匹配即失败」是刻意设计：防止 capture 与 fanout 打开对方的目录（`docs/superpowers/plans/2026-08-09-usage-phase3-realtime.md:39-40, 119`；契约测试 `capture_spool_test.go:14-33 TestCaptureAndFanoutUseDifferentSchemasAndRoots`）。它没有考虑 schema 升版、降级或改名。

现有坏尾隔离也不能直接复用：

- 复制尾部再截断（`wal_segment.go:152-173`），offset 0 时等于把整个文件截空，还要额外占一份磁盘；
- `computeDiskUsage` 递归统计 `quarantine/`（`wal_recovery.go:19-35`），隔离字节不可回收，会产生 `Reclaimable=false` 的容量错误（对 capture 即不可恢复）；
- 没有上限、没有清理；`QuarantinedTails()` 只存单实例内存，生产代码没有调用方。

## 2. 目标与非目标

**目标**

1. 首帧 schema 不属于本 spool、也不属于兄弟 spool 的 `.wal` / `.state`，整组挪进有界、可见、可删除的隔离区，捕获继续。
2. 判据只依赖当前代码里的常量，**不出现任何旧名**（项目规则：禁止改名兼容代码）。
3. 用量运行时在 capture spool 打不开时降级启动：dashboard 可用，健康字段标出捕获不可用，后台重试。
4. 失败与隔离在日志和 `usage.AgentHealth` 中可见，日志带 cause。

**非目标**

- 前端提示与 i18n（健康字段为以后的 UI 预留）。
- 解析外来 schema 的记录内容（包括统计其中未 ack 的条目）。
- 把隔离组自动认领回放（留到真正升 v2 时再设计）。
- `ErrSegmentTooLarge` 的整文件隔离。
- `otel-exporter-snapshots` 旧 schema 条目、`producer-state` 旧名孤儿文件（另行处理）。

## 3. 方案选择

| 方案 | 做法 | 结论 |
|---|---|---|
| **A（采用）** | WAL 打开时持 `.spool.lock` 预扫，按文件组隔离 | 调用方零改动；只动未知 schema；保住兄弟目录护栏 |
| B | 运行时把整个 spool 目录改名挪走再重开 | 否决：其他实例持有的 fd 仍指向旧目录，新数据会写进隔离区；目录里有一个外来文件就会连带挪走当前版本的有效数据 |
| C | 原地跳过外来帧 | 否决：`repairSegmentTail` 会无备份截断最后一个段（`wal_tail.go:18-27`）；compaction 读到外来段失败（`wal_compact.go:105-108`） |

## 4. 设计

### 4.1 WAL 隔离层（`internal/usage/realtime`）

**判定**（持 `.spool.lock`，每次重新 ReadDir）

对 root 下每个 `*.wal`、`*.state`，只解码 offset 0 的首帧（长度、CRC、JSON 均有效时才判定）：

| 首帧 schema | 行为 |
|---|---|
| 等于本 spool 期望值（段：`wal.schema`；state：`wal.schema + walStateSchema`） | 正常流程 |
| 等于**兄弟 spool** 的当前 schema（含 `/state-v1` 变体） | 目录放错，返回 `ErrSchemaMismatch`，不动文件 |
| 其他值 | 加入本次待隔离组 |
| 首帧无效（CRC/长度/JSON 错） | 不在此处理，沿用现有坏尾恢复 |

- 兄弟集合来自包内注册的已知 WAL schema 列表 `[captureSchema, fanoutSchema]`，排除自身。
- 首帧有效、后续帧才出现外来 schema（混合段）：把 `wal_segment.go:64` 与 `wal_index.go:158` 中对 `ErrSchemaMismatch` 的排除改为走现有坏尾隔离（复制尾部 + 截断），与 `applyStateSuffixLocked`（`wal_index.go:242-246`）已有行为统一；有效前缀保留。

**动作**（整组，原子改名，不复制）

1. 先对待隔离文件调用 `noteSegmentNumber` / `noteStateNumber`，保证之后新建的段号、state 号单调。
2. 生成组 id `schema-<uuid>`，目标采用**平铺布局**（避免新增跨平台删目录 API）：
   - `quarantine/schema-<uuid>--<原文件名>`（每个被隔离文件一个）；
   - `quarantine/schema-<uuid>.manifest.json`。
3. 移动：secure 模式用 `appdata.PublishUsageAtomicNoReplace(fsRelative(src), fsRelative(dst))`（Unix linkat+unlink、Windows FileLinkInformation 不覆盖，两平台已有）；非 secure（测试）模式用 `os.Link` + `os.Remove` 保持不覆盖语义。
4. 全部文件移动完成后写 manifest（仅元数据）：`reason`、限长 128 且只保留可打印字符的原 schema、每个文件的原名、字节数、帧数、`quarantinedAt`。manifest 只是说明，缺失不影响统计（崩溃在移动与写 manifest 之间时，按 uuid 前缀归组、按文件 mtime 排序）。
5. sync root 与 `quarantine/` 两个目录；写一行 `app.log`：组 id、文件数、字节数、原 schema（清洗后），不含路径以外的内容。
6. 任一移动失败：已移动的文件保持在隔离区（组仍可见），本次打开返回错误；源文件不会被截断或删除。

**入口**

- `recover()` 开头（`wal_segment.go:30-43`，打开时第一次持锁，最先失败的地方）。
- `rebuildIndexLocked` 开头，在 `cleanupCompactionTempsLocked` 之后、`cleanupSupersededStateLocked` 与 `scanDataIndexLocked` 之前（`wal_index.go:40-47`）。
- 两处共用同一个函数；无外来文件时零动作（幂等，可崩溃重入）。
- 外来 `.state` 被挪走后无需额外代码：`selectActiveStateLocked` 在无 state 时新建空 state（`wal_index.go:95-98`）。
- 若本次挪走了段、但保留了同 schema 的 state（仍引用被挪走的段），在索引重建后强制一次 `rotateStateLocked`，清掉悬空 put。

**有界**

- `computeDiskUsage` 跳过 `quarantine/` 子树；隔离区不再挤占 capture 288MiB 预算的准入额度。
- 隔离区单独上限：**128MiB 且最多 16 组**（常量，测试可注入小值）。现有 `.corrupt` 坏尾文件每个算一组，一并计入。
- 每次隔离或坏尾隔离后执行淘汰：按组时间（manifest `quarantinedAt`，缺失时取组内最新文件 mtime）从旧到新删除整组，直到满足上限；**本次刚产生的组不删**（单组超过上限时保留并写 warn 日志）。
- 删除走 `appdata.SecureRemove`（secure）/ `os.Remove`（非 secure）；每删一组写一行日志（组 id、字节数、帧数）。
- 坏尾隔离 `quarantineTail` 的预算检查改为对照隔离区上限，而不是 spool 预算。

**统计**

- 新增包级函数 `CaptureQuarantineStats() (QuarantineStats, error)`：通过 `appdata.SecureReadDir` 读取 capture spool 的 `quarantine/`，返回组数、总字节数、最近隔离时间。
- 按磁盘现状计算，不依赖某个实例的内存记录；spool 打不开时同样可用。
- `QuarantinedTails()` 保留原样（测试在用）。

### 4.2 降级启动与健康字段

**消费端降级**（`internal/usage/runtime/realtime_hook.go`）

1. `Start` 中 `OpenSpool` 失败时：`setFailure(capture_spool_open_failed)`，记录 `unavailableSince`，带 cause 写日志，**返回 nil**。
2. 启动后台重试循环：间隔 5 秒起翻倍，上限 5 分钟；打开成功后清除失败码、`unavailableSince` 归零、开始 drain。
3. 后续 hook（`otelControl` 等）照常启动；dashboard、明细查询不受影响。
4. `Shutdown`：先取消重试上下文，再等待循环退出；退避等待必须可被取消（common-mistakes「退出钩子不与启动流程串行」）。

**健康字段**（`internal/usage/types.go:236 usage.AgentHealth`，只加数值字段，各层清洗器只改写字符串，无需改动）

| 字段 | 含义 | 来源 |
|---|---|---|
| `captureQuarantinedGroups` int64 | 隔离区组数 | `CaptureQuarantineStats()` |
| `captureQuarantinedBytes` int64 | 隔离区字节数 | 同上 |
| `captureSpoolUnavailableSince` int64 | capture spool 不可用起始时间（Unix ms），0 表示可用 | `RealtimeHook` |

- `RuntimeHealth`（`realtime_hook.go:34`）新增对应 setter；`Project`（`:58-76`）写入新字段。
- 统计在每秒一次的 `recordDrainHealth`（`:198-215`）里刷新；降级期间由重试循环刷新。

**Relay 侧**（`internal/app`、`internal/usage/runtime`）

1. `newDesktopUsage`：把 `RuntimeHealth` 的创建从 `prepareDesktopRelay` 内部（`usage_desktop.go:111`）提到外层，准备失败时也挂到 desktop 上，失败码不再丢失。
2. `relayRealtimeHook.Start` 失败（`relay_realtime_hook.go:92-95`）：记失败码 `relay_capture_start_failed`（桌面侧失败码可原样到达 `GetUsageHealth().Agent.LastError`）。
3. `projectDesktopRuntimeHealth`（`usage_desktop_resources.go:68-75`）同步拷贝新增字段。

**日志补 cause**（common-mistakes「启动期失败只打固定文案、丢掉 error」）

- `runner_usage.go` 的「用量捕获启动失败」与 OTel 降级启动：原文案常量不变，另起一行记录脱敏后的 cause。
- 保持 `TestDesktopStartsProxyWhenUsageCaptureStartFails` 对文案常量「不含 cause、不含 TOKEN」的断言；新增文案常量加入 `TestDesktopUsageFailureMessagesDoNotExposeTokens`。

**不动**：前端、i18n、scan-progress 的三处严格解码白名单（health 不经过它们）。`usageApi.healthResult` 已透传未知字段。

## 5. 测试（TDD：先写测试并确认失败）

**WAL 层**（包内 `openCaptureSpoolWithBudget`；夹具用 `encodeFrame("example.usage.capture/v0", …)` 与 `encodeCaptureRecord`，state 帧参照 `wal_state_recovery_test.go:48-54`；schema 字符串保持中性）

1. 外来 `.wal` + `.state` 整组 → 打开成功；隔离区出现 2 个文件 + manifest；新记录可 `SubmitDurable` 并 `Replay`；再次打开不产生新组。
2. 兄弟 schema（fanout 打开 capture 根）→ 仍 `ErrSchemaMismatch`，文件字节不变；原契约测试保持不改。
3. 外来段是最后一个段 → 字节完整进入隔离区，不被原地截断；只有外来 `.state` → 隔离并新建 state；混合段 → 有效前缀可回放、尾部进入坏尾隔离；隔离后新段号大于被隔离段号。
4. `quarantine/` 字节不计入 `diskUsed`（容量测试）；注入小上限 → 超限删最旧组、保留最新组、本次新组不删。
5. 注入移动失败（hook）→ 源文件完整、打开返回错误；实例 A 隔离、实例 B 的 `CaptureQuarantineStats()` 读到一致数字；`t.Setenv("HOME", t.TempDir())` + `OpenCaptureSpool()` 覆盖 secure 路径。

**运行时与桌面**

1. `RealtimeHook` 用会失败的 `OpenSpool` 启动 → `Start` 返回 nil、失败码与 `captureSpoolUnavailableSince` 已设、后续 hook 已启动；切换为可打开 → drain 恢复、字段归零、失败码清除。
2. 退避等待期间 `Shutdown` 立即返回。
3. 新字段穿过 `service.GetHealth` 清洗后仍在；`relay_capture_start_failed` 可在 `GetUsageHealth` 读到。
4. 端到端（`internal/app`，HOME 隔离）：临时 HOME 放一组外来 capture 文件 + `vibeone-relay.json` reserved > durable → 生产装配 `newDesktopUsage` 成功、observer 挂上、一个 relay 请求落盘；OTel 路径打开 capture 成功。
5. 现有 fail-open 测试（`runner_failopen_test.go`、`usage_desktop_health_test.go`、`usage_desktop_failopen_test.go` 等）全部保持通过。

所有新测试在任何 logger / appdata 调用之前 `t.Setenv("HOME", t.TempDir())`。

## 6. 验证

1. CLAUDE.md 基线：`go build ./... && go test ./...`（统一在临时 HOME 下执行，因为现有测试会写真实 `~/.vibeone`，另有任务处理；PR 中注明这一偏离），`GOOS=linux go build ./internal/usage/... ./internal/cursor/ ./internal/certs/`，`GOOS=windows go build ./internal/cursor/ ./internal/certs/`，另加 `GOOS=windows go build ./internal/usage/realtime/ ./internal/appdata/`；`cd frontend && npm run build && npm test`；`git diff --check`。
2. 真机副本探针（env-gated，默认 `t.Skip`）：`VIBEONE_PROBE_WAL_QUARANTINE=1`，把真实 `~/.vibeone/data/usage/capture-spool` 复制进临时 HOME 后调用 `OpenCaptureSpool()`，打印隔离组、字节、帧数、打开结果；执行前后对真实目录做 Lstat 比对。完整输出贴进交付说明（common-mistakes「env-gated 探针不跑 = 不存在」）。
3. 独立代码审查：`superpowers:requesting-code-review` 子代理。
4. 收尾：在 `docs/spec/common-mistakes.md` 追加本次教训（schema 防护只考虑放错目录、未考虑升版/改名；隔离计入预算导致不可回收；隔离状态只在内存）。

## 7. 执行约束

- 不开 worktree：改名改动（含新 `captureSchema`）未提交，基于 HEAD 的 worktree 拿到的是旧代码。在主工作区只改相关文件，不 commit。
- 「测试写真实 home」盘点正在主工作区逐包运行 `go test`，其完成前不修改代码。

## 8. 风险

| 风险 | 缓解 |
|---|---|
| 以后出现 v1/v2 两代都带自动隔离，降级回旧版会把新版未 ack 数据挪进隔离区，超限后被删 | 只挪不删；上限 128MiB/16 组给足窗口；日志记录每次隔离和删除；认领回放留到升版时设计 |
| 兄弟判定依赖已知 schema 列表，新增第三种 WAL 时漏登记 | 列表集中在一处，新增 WAL 构造时必须登记；加一条测试断言所有 `openSegmentWAL` 调用的 schema 都在列表中 |
| 降级后长时间捕获不可用无人察觉 | `captureSpoolUnavailableSince` 与日志；UI 提示作为后续任务 |
| Windows 上 linkat 语义差异 | 复用 appdata 已有的两平台 `PublishUsageAtomicNoReplace`；跨编译 realtime 与 appdata |
