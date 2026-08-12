# Usage Phase 1 Data Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 建立可恢复、可增量、可查询的本地用量事实库，并达到 Claude Code/Codex 冻结快照的 Session parity。

**Architecture:** `internal/usage` 定义稳定领域契约；后台 `--usage-agent` 是 SQLite/CAS 唯一 writer，collectors 只生成 `IngestBatch`，Wails 通过本地 IPC 调用服务。SQLite WAL 保存事实、游标、FTS 和价格快照，压缩 CAS 保存可逐字节恢复的原始内容。

**Tech Stack:** Go 1.25、`database/sql`、`modernc.org/sqlite`、SQLite WAL/FTS5、gzip、Wails v3、Unix domain socket / Windows named pipe。

---

## 文件结构

- `internal/usage/types.go`：稳定 DTO、device/terminal、四级 capture、`Settings`、`Health`、`IngestBatch` 与采集报告。
- `internal/usage/store/`：migration、SQLite repository、CAS、FTS、事务与恢复。
- `internal/usage/{pricing,aggregate,collector,agent,service}/`：价格、bucket、历史解析、后台进程和查询服务。
- `internal/bridge/usage.go`：固定的 Wails API；只通过 agent IPC，不直接打开数据库。
- `internal/usage/testdata/`：Claude、Codex、legacy、损坏尾行、duplicate、fork golden fixtures。

### Task 1: 锁定领域契约和安全数据目录

**Files:** Create `internal/usage/types.go`; Modify `internal/appdata/{paths,migrate}.go`, design spec lines 185-186/224; Test types/appdata

- [ ] **Step 1: Write failing tests/preflight** — 任何并行实现前确认 spec 仍命中旧 trace 路径与“UI重启从cursor补事件”；测试 canonical/device/capture/batch/settings/path layout。
- [ ] **Step 2: Verify RED** — Run: `rg -n 'internal/usage/trace|UI 重启后从最后 cursor 补事件' docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md && go test ./internal/usage ./internal/appdata -run 'Canonical|UsageLayout' -count=1`; Expected: 两类旧契约命中且 tests FAIL。
- [ ] **Step 3: Implement the minimum contract**
  ```go
  type SourceSettings struct { Enabled bool; Roots []string }
  type ToolSources struct { ClaudeCode SourceSettings; Codex SourceSettings }
  type PricingSettingsView struct { CatalogVersion string; EffectiveAt time.Time; OfficialModels []CatalogModelOption; CurrentPrices []PriceEntrySummary; ModelAliases map[string]string; UnknownModels []UnknownModel }
  type Settings struct { Sources ToolSources; OTelEnabled bool; Pricing PricingSettingsView; ScanIntervalMinutes int; BackfillDays int }
  type SettingsUpdate struct { Sources ToolSources; ModelAliases map[string]string; ScanIntervalMinutes int; BackfillDays int }
  type Health struct { Agent AgentHealth; Sources []SourceHealth; Gaps []DataGap }
  type IngestBatch struct { Sessions []Session; Requests []LogicalRequest; Attempts []NetworkAttempt; Events []Event; Artifacts []Artifact; Observations []Observation; Checkpoint *CollectorCheckpoint }
  type CollectReport struct { Status CollectStatus; Discovered int; Imported int; Skipped int; Warnings []string }
  ```
  定义 domain/settings；所有 getter 从 Usage root 派生，含 overlay state/lock、raw root、catalog/temp，owner-only。立即把 spec:224 改为 `internal/usage/{realtime,otel,overlay}`，并把 :186 改成“agent→Wails IPC cursor 可续传；Wails→JS event 仅 best-effort invalidation；UI mount/reconnect full query”，不得声称 frontend ack/cursor replay。
- [ ] **Step 4: Verify GREEN** — Run: `! rg -n 'internal/usage/trace|UI 重启后从最后 cursor 补事件' docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md && go test ./internal/usage ./internal/appdata -count=1`; Expected: PASS，Windows 只检查路径不套 Unix mode。
- [ ] **Step 5: Commit** — `git add internal/usage internal/appdata docs/superpowers/specs/2026-08-09-local-usage-dashboard-design.md && git commit -m "feat(usage): 定义用量领域契约"`

### Task 2: 建立 SQLite WAL schema 与事务入口

**Files:** Create `internal/usage/store/migrations/001_initial.sql`, `internal/usage/store/sqlite.go`, `internal/usage/store/ingest.go`, `internal/usage/store/permissions_unix.go`, `internal/usage/store/permissions_windows.go`; Test `internal/usage/store/sqlite_test.go`, `internal/usage/store/ingest_test.go`, `internal/usage/store/permissions_test.go`

- [ ] **Step 1: Write the failing tests** — 临时 DB 断言 WAL/FK/timeout；重复 Ingest 不翻倍，失败不推进 cursor；schema 含 device/terminal、四级 capture、scan/gap/health、`usage_event_journal`，且关键 filter/FK columns 有索引；fact commit 与对应 event cursor 原子成功或一起回滚。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/store -run 'Open|Ingest' -count=1`; Expected: FAIL，`store.Open` 未定义。
- [ ] **Step 3: Implement schema and ingest** — migration 建 facts/artifacts、bucket/cache、legacy/cursor、scan/gap/health、`usage_event_journal(cursor INTEGER PRIMARY KEY,name,payload_json,created_at)`、tombstone/pricing/alias/settings；Session/Request 存 device/terminal/capture。bucket key 含 timezone/version/start/dimensions；canonical/provenance UNIQUE。索引覆盖 filter dimensions+time、各 FK+time、bucket timezone/version/time、cursor/gap source。`Store.Ingest` 单 transaction upsert facts/refs/checkpoint/health 并插入事件取得 cursor；WAL+FK+NORMAL，Unix 0700/0600，Windows DACL。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/store -run 'Open|Ingest|Permission' -count=1`; Expected: PASS；`go test -race ./internal/usage/store -run TestConcurrentReaders -count=1` Expected: PASS；`GOOS=windows go test -c ./internal/usage/store -o /tmp/usage-store-windows.test.exe` Expected: exit 0。
- [ ] **Step 5: Commit** — `git add internal/usage/store && git commit -m "feat(usage): 建立本地事实数据库"`

### Task 3: 实现压缩 CAS 与崩溃恢复

**Files:** Create `internal/usage/store/blob.go`, `internal/usage/store/reconcile.go`; Test `internal/usage/store/blob_test.go`, `internal/usage/store/reconcile_test.go`

- [ ] **Step 1: Write the failing tests** — 两次写入同一 bytes 得到同一 `sha256:<hex>` 且单文件；读取与原文逐字节一致；模拟 temp-only、blob-only、missing-ref 后 `Reconcile` 给出可恢复 orphan/missing 清单。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/store -run 'Blob|Reconcile' -count=1`; Expected: FAIL，CAS API 尚不存在。
- [ ] **Step 3: Implement atomic CAS**
  ```go
  type BlobStore interface { Put(context.Context, io.Reader) (usage.Artifact, error); Open(context.Context, string) (io.ReadCloser, error); Reconcile(context.Context, *sql.DB) (ReconcileReport, error) }
  ```
  SHA-256 原文、gzip 临时文件、`Sync`、`0600`、原子 rename 到 `appdata.UsageBlobPath(hash)`；DB 引用在文件落盘后提交。`Reconcile` 删除过期 temp，报告 missing refs，并只 GC `ref_count=0` 的 CAS。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/store -run 'Blob|Reconcile' -count=1`; Expected: PASS；Run: `git diff --check` Expected: no output。
- [ ] **Step 5: Commit** — `git add internal/usage/store && git commit -m "feat(usage): 增加压缩内容存储"`

### Task 4: 建立全文索引与查询 primitive

**Files:** Create `internal/usage/store/search.go`, `internal/usage/store/query.go`; Modify `internal/usage/store/migrations/001_initial.sql`; Test `internal/usage/store/search_test.go`, `internal/usage/store/query_test.go`

- [ ] **Step 1: Write the failing tests** — prompt/response/tool/header/error/raw JSON 可命中；二进制只按 metadata；相同 filter 的 dashboard/list/export ID 集合一致；删除清理 facts/FTS/CAS refs 且 tombstone 阻止重导；30D/90D Dashboard、Session filter、Request cursor 和 FTS 的 `EXPLAIN QUERY PLAN` 命中预期索引且不全表扫描 facts。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/store -run 'Search|Query' -count=1`; Expected: FAIL，FTS 表和 query API 缺失。
- [ ] **Step 3: Implement FTS5 and indexed queries** — 建 `search_documents` 与 content-linked `usage_fts`/triggers；实现参数化 Dashboard/Session/Request/Search/Export/Delete/Health、稳定 cursor pagination，并在 query tests 对 `EXPLAIN QUERY PLAN` 的 index name/无 facts scan 做断言。列表不打开 CAS；Delete transaction 写 identity hash tombstone、删 facts/FTS、递减 refs并重建全部已缓存时区，transaction 后 GC 零引用 blob。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/store -run 'Search|Query' -count=1`; Expected: PASS；Run: `go test ./internal/usage/store -run TestSearchRejectsFTSSyntaxInjection -count=1` Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/store && git commit -m "feat(usage): 增加全文检索"`

### Task 5: 固化官方价格快照和费用算法

**Files:** Create pricing `{catalog,cost,alias,update}.go`, catalog JSON, `scripts/release-usage-catalog/main.go`, `.github/workflows/release-usage-catalog.yml`, `docs/release/usage-price-catalog.md`; Test pricing package and publisher `main_test.go`

- [ ] **Step 1: Write the failing tests** — 费用/unknown/snapshot/current 与 Settings/alias；fake GitHub release asset/digest，拒绝缺失、>2MiB、10s timeout、wrong digest/schema/time/provider/alias compatibility；atomic install、自动零网络。publisher test 锁定 `permissions: {contents: write}`、exact asset，且 `gh release view "$TAG"` 必须在 upload 前；missing release hard-fail。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/pricing ./scripts/release-usage-catalog -count=1`; Expected: FAIL，catalog loader/publisher 未定义。
- [ ] **Step 3: Implement digest-verified catalog and publisher** — trust root 是 HTTPS GitHub API 固定 owner/repo；验 asset digest/schema/time/provider/aliases，temp/fsync/rename。workflow 声明 `workflow_dispatch.inputs.tag`、`permissions: { contents: write }`、`GH_TOKEN: ${{ github.token }}`；run：`TAG="${{ inputs.tag }}"; gh release view "$TAG" >/dev/null; go run ./scripts/release-usage-catalog --catalog internal/usage/pricing/catalog/2026-08-09.json; gh release upload "$TAG" cursorhub-usage-price-catalog.json --clobber`。只允许已有 app release；runbook 说明先建 release 并核 API digest。Bridge check 是唯一下载入口。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/pricing ./scripts/release-usage-catalog -count=1 && go test ./internal/usage/store -run 'Test(PricingSnapshotIsImmutable|CurrentPriceDoesNotWrite)' -count=1`; Expected: PASS，fake 仅显式 check 调用；publisher 输出 exact asset且 workflow/runbook 可复制。
- [ ] **Step 5: Commit** — `git add internal/usage/pricing scripts/release-usage-catalog .github/workflows/release-usage-catalog.yml docs/release/usage-price-catalog.md && git commit -m "feat(usage): 固化官方价格快照"`

### Task 6: 实现 30 分钟聚合与可重建口径

**Files:** Create `internal/usage/aggregate/bucket.go`, `internal/usage/aggregate/session.go`; Test `internal/usage/aggregate/bucket_test.go`, `internal/usage/aggregate/session_test.go`

- [ ] **Step 1: Write the failing tests** — `12:29:59`/`12:30:00` 分桶正确；同一 UTC facts 在 `UTC`/`Asia/Shanghai` 形成不同缓存 key；首次新时区查询只懒构建一次；ingest 重建所有已缓存时区；aggregation version 升级不复用旧行；Token 互斥、active time 正确、重建幂等。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/aggregate -count=1`; Expected: FAIL，aggregate 包不存在。
- [ ] **Step 3: Implement pure aggregation** — `BucketStart`、`BuildBuckets(facts, location, aggregationVersion)`、`MeasureSession` 只返回值。query 第一次看到 timezone 时登记 `bucket_cache_timezones` 并懒构建；`Ingest` transaction 查询已缓存 timezone 集合，按受影响 UTC 范围逐一重建当前 version；费用先 attempt 后 request/session/bucket。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/aggregate ./internal/usage/store -run 'Bucket|Session|Rebuild' -count=1`; Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/aggregate internal/usage/store && git commit -m "feat(usage): 增加可重建聚合"`

### Task 7: 建立增量 cursor、扫描编排和 tombstone

**Files:** Create `internal/usage/collector/{collector,coordinator,fingerprint,disk}.go`; Test coordinator/fingerprint/disk tests

- [ ] **Step 1: Write the failing tests** — recent90d 优先、完整 append、partial/skipped 不推进、tombstone、scan/health/gap facts。注入 disk-stat/estimator：`required=ceil(estimatedNewBytes*1.25)`；free<required 时 backfill 不 open/read/推进 cursor，写 recoverable `backfill_paused_low_space` gap/Health/action；recent/live 继续；提高 free 后下一次 backfill 续跑。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/collector -count=1`; Expected: FAIL，Coordinator 未定义。
- [ ] **Step 3: Implement collector protocol**
  ```go
  type Collector interface { ID() string; Discover(context.Context, usage.Settings) ([]Candidate, error); Scan(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) }
  ```
  fingerprint 使用 clean path/size/mtime/首尾hash/parser version；Coordinator 排序 recent/backfill/batching。每个 backfill batch 在读取前用 injected disk stat + estimator 对 `UsageDataRootPath()` preflight 1.25 safety factor；低空间只暂停 backfill并报告 free/required/action，recent与realtime不受影响。scan_runs/collector_health/data_gaps 持久化；只有 complete batch checkpoint 在 Store commit 生效。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/collector -count=1`; Expected: PASS；Run: `go test -race ./internal/usage/collector -count=1` Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/collector && git commit -m "feat(usage): 增加增量扫描编排"`

### Task 8: 实现 Claude Code collector

**Files:** Create `internal/usage/collector/claude/roots.go`, `internal/usage/collector/claude/parser.go`; Test `internal/usage/collector/claude/parser_test.go`; Fixtures `internal/usage/testdata/claude/{projects,transcripts,duplicate,partial}`

- [ ] **Step 1: Write the failing golden test** — projects/transcripts 同 native ID 只产一 Session；多 root 选 size 大、再选 mtime 新、再按 path 排序；assistant UUID token 只计一次；cache creation 总量与 TTL breakdown 取 max；损坏尾行标 partial。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/collector/claude -count=1`; Expected: FAIL，Claude collector 未定义。
- [ ] **Step 3: Implement parser** — 扫默认目录、`CLAUDE_CONFIG_DIR`、profiles、Desktop/Cowork roots 和自定义 roots；以 basename 为 native ID、首次 cwd 定项目，提取 device/terminal。保留原始 JSONL，usage 归一为互斥分量；能从 transcript usage turn 归组模型调用时输出 `request_inferred`，只有 Session 语义时输出 `session_only`，不伪造 wire fields。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/collector/claude -count=1`; Expected: PASS；Run: `go test ./internal/usage/collector/claude -run TestFixtureMatchesVibeSemantics -count=1` Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/collector/claude internal/usage/testdata/claude && git commit -m "feat(usage): 采集 Claude 历史"`

### Task 9: 实现 Codex collector 与 fork replay 去重

**Files:** Create `internal/usage/collector/codex/roots.go`, `internal/usage/collector/codex/header.go`, `internal/usage/collector/codex/parser.go`, `internal/usage/collector/codex/replay.go`; Test `internal/usage/collector/codex/parser_test.go`, `internal/usage/collector/codex/replay_test.go`; Fixtures `internal/usage/testdata/codex/{live,archived,duplicate,fork,subagent,partial}`

- [ ] **Step 1: Write the failing golden test** — live/archive 同 ID 选完整副本；`session_meta.payload.id` 是 native ID；fork/subagent 独立 Session 且保留 parent edge；复制的 `token_count` prefix 不计入 child；重复 cumulative total 不翻倍。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/collector/codex -count=1`; Expected: FAIL，Codex collector 未定义。
- [ ] **Step 3: Implement two-pass parser** — 扫每个 `$CODEX_HOME/{sessions,archived_sessions}`；先读 header 并为 duplicate/parent/fork/subagent 建 compact token fingerprint index，再解析选中副本。优先 `last_token_usage`，否则对 cumulative total 做非负 delta；扣 cached/reasoning，提取 device/terminal，保存 JSONL 与 parent relation；可归组 response item/usage turn 时输出 `request_inferred`，其余为 `session_only`。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/collector/codex -count=1`; Expected: PASS；Run: `go test ./internal/usage/collector/codex -run 'Replay|Archive|Append' -count=1` Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/collector/codex internal/usage/testdata/codex && git commit -m "feat(usage): 采集 Codex 历史"`

### Task 10: 一次性导入 legacy usage.json

**Files:** Create `internal/usage/collector/legacy/parser.go`; Test `internal/usage/collector/legacy/parser_test.go`; Fixture `internal/usage/testdata/legacy/usage-v2.json`

- [ ] **Step 1: Write the failing test** — daily totals 写入 `legacy_usage_daily`；recent events 仅作为 excluded observation，不与 daily 重复计费；原 JSON 保存 CAS；相同文件 hash 重跑零新增，源文件保持不变。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/collector/legacy -count=1`; Expected: FAIL，legacy parser 未定义。
- [ ] **Step 3: Implement import** — 读取 `appdata.UsageFilePath()` schema v1/v2；以 `sha256(file bytes)` 为 provenance/cursor；daily 作为 `cursorhub-legacy` aggregate，recent event 标 `rollup_excluded=true`；成功 transaction 后记录 imported hash，不改名、不删除旧文件。
- [ ] **Step 4: Verify GREEN** — Run: `go test ./internal/usage/collector/legacy ./internal/usage/store -run 'Legacy|Excluded' -count=1`; Expected: PASS。
- [ ] **Step 5: Commit** — `git add internal/usage/collector/legacy internal/usage/testdata/legacy && git commit -m "feat(usage): 导入旧版用量数据"`

### Task 11: 独占 agent lifecycle、IPC event stream 与 16-method Bridge

**Files:** Create `internal/usage/agent/{runner,client,server,events,scheduler,installer,install_spec,leader,ipc_unix,ipc_windows,installer_darwin,installer_windows,installer_other,leader_unix,leader_windows}.go`, store events, service, bridge; Modify `main.go`, app runner, store migration/ingest; Test agent `{runner,client,events,scheduler,installer,leader}_test.go`, store/service/bridge/app; Generate `frontend/bindings/cursor/internal/bridge/usageservice.js`

- [ ] **Step 1: Write failing ownership/API/scheduler tests** — `--usage-agent`无Wails、single writer、UI shutdown独立；固定 `com.cursorhub.usage-agent`/`\\CursorHub\\UsageAgent`、per-user ACL、16 methods、local reinstall。scheduler 测 start立即/默认30m/interval reset/shutdown；scheduled=`scan`。相同 scan coalesce；scan 中 manual `rebuild_index` 返回 typed queued，单 pending slot，结束后恰跑一次；重复 rebuild 共享 queue token/result。首次 recent90d，后续 backfill。
- [ ] **Step 2: Write failing resumable-event tests** — agent commit 后持久化单调 cursor；`WatchUsageEvents(afterCursor,wait=25s)` ordered，cursor 7 断线后从 7 重连；payload 带十进制 cursor 且无 raw。Wails event 明确定义为 best-effort invalidation：无 JS consumer 也可推进 bridge cursor；注入“调用 `app.Event.Emit` 后、cursor fsync 前 crash”则重启 replay。测试不得把 Emit bool 当 delivery ack。
- [ ] **Step 3: Verify RED** — Run: `go test ./internal/usage/store ./internal/usage/agent ./internal/usage/service ./internal/bridge ./internal/app -run 'Usage|Event|Schedule|Leader|Install' -count=1`; Expected: FAIL，event/scheduler/agent/service 不存在。
- [ ] **Step 4: Implement ownership and scheduling** — register service/events/watcher。runner wires Scheduler→Coordinator；start recent90d，默认30m/reset-on-setting。mode-aware single-flight：相同 mode共享 result；不同 mode入单槽，`rebuild_index` 优先且不被 scan 吞掉，完成当前后运行一次；caller 收 `running|queued|completed` + queue/run token。later ticks取backfill，shutdown cancel+wait。event long-poll；Emit bool ignored；Phase2 full query补齐。
- [ ] **Step 5: Register exactly 16 bridge methods** — Dashboard、Session list/detail、Request list/detail、Artifact、Search、Settings get/update、typed Scan、Export、Delete、Health，加 Agent/OTel setters 与 price update。大多数经 IPC；`GetUsageHealth` 在 IPC 不可达时仍返回 bridge-local `Agent.IPCConnected=false`，供 UI polling；agent enabled 由本地 installer 执行；Relay 没 setter。
- [ ] **Step 6: Verify GREEN and generate bindings** — Run: `go test -race ./internal/usage/... ./internal/bridge ./internal/app -count=1 && wails3 generate bindings -f '' -clean=true`; Expected: PASS，生成 `usageservice.js` 导出 16 个方法；`git diff --check` 无输出。
- [ ] **Step 7: Commit** — bindings 为 ignored build artifact，不提交；Run `git add main.go internal/app/runner.go internal/bridge/usage.go internal/usage/{agent,service,store} && git commit -m "feat(usage): 启动本地用量服务"`。

### Task 12: 建立 parity、恢复和性能 Gate

**Files:** Create `internal/usage/integration/{parity,recovery,performance}_test.go`, `internal/usage/testdata/{manifest.json,reference/session_ids.json}`, `scripts/usagefixture/{main.go,vibe-reference.mjs}`, `scripts/usage-windows-smoke.ps1`

- [ ] **Step 1: Write failing gates** — manifest/reference parity、idempotence、failpoints；Windows smoke 原生断言 owner DACL、DB WAL/SHM close/reopen、named-pipe ACL、>260-char path、shared OS lock、agent restart/UI退出后后台scan、Task lifecycle、`DeleteUsage` 后 facts/FTS/CAS-ref/zero-ref blob GC。
- [ ] **Step 2: Verify RED** — Run: `go test ./internal/usage/integration -count=1`; Windows additionally: `New-Item -ItemType Directory -Force artifacts | Out-Null; go build -o artifacts/usage-smoke-cursorhub.exe .; pwsh -File scripts/usage-windows-smoke.ps1 -Binary artifacts/usage-smoke-cursorhub.exe -Evidence artifacts/usage-windows-native.json`; Expected: binary exists；integration/native checklist FAIL on missing contracts。
- [ ] **Step 3: Complete reproducible harness** — Run: `VIBE_USAGE_REPO="${VIBE_USAGE_REPO:?set valid vibe-usage repo path}" go run ./scripts/usagefixture --source "${CURSORHUB_USAGE_FIXTURE_SOURCE:?set fixture source}" --manifest internal/usage/testdata/manifest.json --reference internal/usage/testdata/reference/session_ids.json`；adapter 生成 reference，manifest 固化 relative path/hash/双方 parser commit。perf 仅显式 env 运行 8.87GB corpus，输出 hardware/OS/cold/warm/5 samples。
- [ ] **Step 4: Run completion verification** — Baseline: `go test ./internal/usage/... ./internal/appdata ./internal/bridge ./internal/app -count=1 && go test -race ./internal/usage/... -count=1 && go build ./... && go test ./... && (cd frontend && yarn build) && git diff --check`；perf: `test -z "${CURSORHUB_USAGE_PERF_FIXTURE:-}" || go test ./internal/usage/integration -run TestPerformance -count=1`；Windows: `New-Item -ItemType Directory -Force artifacts | Out-Null; go build -o artifacts/usage-smoke-cursorhub.exe .; pwsh -File scripts/usage-windows-smoke.ps1 -Binary artifacts/usage-smoke-cursorhub.exe -Evidence artifacts/usage-windows-native.json`。Expected: build/binary/baseline gates；Windows JSON PASS full checklist；cross-compile不可替代。
- [ ] **Step 5: Commit** — `git add internal/usage/{integration,testdata} scripts/usagefixture scripts/usage-windows-smoke.ps1 && git commit -m "test(usage): 固化会话一致性门禁"`

## 执行顺序与边界

按 Task 1→12 串行执行；Task 8/9 只能在 Task 7 接口稳定后并行。Phase 1 独占 agent lifecycle/installer/leader/query+event IPC/Wails bridge 与 bindings；Phase 3 不得重新创建这些职责，只补 updater/app-uninstall/orphan cleanup。Phase 1 不接 Relay/OTel transport capture、不实现 Vue；Phase 3 realtime adapter 通过 agent IPC 适配 `IngestBatch`，不依赖 concrete store。
