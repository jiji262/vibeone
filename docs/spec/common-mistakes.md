# CursorHub 常见错误

## Usage 历史采集

### 在首个写入后才决定重复副本

- **根因**：Codex live/archive 的完整度选择按候选逐个执行；Coordinator 又会按阶段和 mtime 重排，较新但较小的 live 文件可能先写入。
- **为何漏检**：collector 单测沿用 Discover 的 size 顺序，且绕过 `Scanner` 的 history wrapper。
- **预防**：同一轮所有通过磁盘预检的候选必须先完成 `PrepareScanRun`，冻结 duplicate/replay 计划后才能首次 Ingest。任何 wrapper 都要保留 `PrepareScanRun`、`ScanPlanner`、`PagedScanner` 的可选能力。
- **回归入口**：真实测试链必须覆盖 `Scanner → historyCollector → Coordinator → Codex`，并断言只保留完整 archive 的 root artifact。

### 把冻结前缀误当成严格元数据快照

- **根因**：Discover 后 rollout 正常 append 会改变 size/mtime；若 Prepare 阶段要求元数据完全相等，就会拒绝仍然有效的冻结前缀。
- **预防**：同一文件 ID 的增长使用 `candidatePrefixStillValid`；读取、哈希和 checkpoint 仍以 Discover 时冻结的 size 为界。同尺寸替换或文件 ID 改变必须重试。

## OTel 恢复

### capture snapshot ID 与恢复 planner 不一致

- **根因**：`FanoutPlanner` 默认生成随机 snapshot ID，测试或生产若分别重建 planner，capture envelope 会引用 catalog/registry 中不存在的 ID。
- **预防**：先持久化 `ExporterSnapshotCatalog`，再把返回 ID 显式传给 capture-time planner；历史恢复只按该 ID 加载，不能回退到当前 exporter 配置。
- **容量规则**：canonical exporter snapshot 相同则复用 durable ID；配置不同仍受 catalog pressure 保护，不能为腾空间删除仍可能被未 ack capture 引用的条目。

## 持久索引代际

### 只实现代际写入，不实现代际回收

- **根因**：`discovery_record_generations` 每次重新 inspect 都新建一份完整代际并切换 active 指针；旧代际立刻不可达，但只有 `AbortRecordStages` 会删行（且仅限 staging）。
- **为何漏检**：内存版 `ephemeralDiscoveryRecords` 有 `collectInactive`，SQLite 版没有；单测只断言 winner 正确，从不断言表行数。
- **预防**：任何「stage → activate → 旧代际作废」的持久结构，落地时必须同时写有界回收（单趟 ≤ 4096 行）并接在 activate / prune / invalidate 三个入口后；新增测试必须断言行数收敛，而不只是查询结果正确。

### bump `index_version` 会让旧行永久孤儿

- **根因**：`Load` / `Prune` / `Invalidate` 全部按 `(source_id, index_version, parser_version)` 限定作用域。把 `claude-discovery-v1` 改成 `v2` 后，旧行既读不到也删不掉，每个历史文件留下一条最大 1 MiB 的 payload。
- **预防**：凡是 bump `index_version` / `parser_version` 常量，必须在同一次改动里加 migration 清理被取代的旧作用域行。migration 每次启动都会重跑，清理语句要写成幂等的限定删除。

## 前端测试

### 测试文件漏 import `wailsSetup.mjs`，且没有 test runner

- **根因**：`src/state/*.js` 会传递性引入 `@wailsio/runtime`，该模块在顶层读 `window.location.origin`；Node 下必须先 import `tests/wailsSetup.mjs` 造 stub。
- **为何漏检**：`frontend/package.json` 长期没有 `test` script，`frontend/tests/*.test.mjs` 谁都没跑过，一个 `window is not defined` 的崩溃潜伏了整条分支。
- **预防**：新增 `frontend/tests/*.test.mjs` 第一行 import 顺序固定为 `node:test` → `node:assert/strict` → `./wailsSetup.mjs` → 业务模块；改动前端后跑 `npm test`（`node --test "tests/*.test.mjs"`）。

## Artifact 分段读取

### 在 chunk EOF 时过早返回整个 artifact EOF

- **根因**：底层 chunk 到达 EOF 只代表当前 segment 结束，不代表 manifest 中的后续 segment 不存在。
- **预防**：`artifactChain.Read` 必须在 segment 边界推进到下一 chunk，并分别验证每段实际长度与 manifest `byte_length`；至少覆盖两段、精确边界与跨边界 append。
