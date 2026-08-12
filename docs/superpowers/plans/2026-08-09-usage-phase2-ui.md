# 本地用量 Dashboard — Phase 2 UI Implementation Plan

> **For agentic workers:** Codex MUST use `superpowers:executing-plans` task-by-task；Claude 可使用 `superpowers:subagent-driven-development`。Steps use checkbox (`- [ ]`) syntax for tracking.
>
> **2026-08-12 handoff audit:** 仅回填当前源码可证明且已在本机重新验证的实现/绿色步骤。历史 RED、逐任务独立 commit、桌面 smoke 保持未勾选；构建命令以当前 `npm run build` 为准。

**Goal:** 在 CursorHub 新增离线的用量主 Tab，使用户能以一致的筛选口径查看 Dashboard、Session、请求、原始证据、搜索、导出、删除和采集设置。

**Architecture:** Phase 1 的 `bridge.UsageService` 是唯一入口；`usageApi.js` 静态导入 Task 11 生成的 binding，并由 `createUsageApi(bindings)` 为 Node tests 注入 fake。`usageQuery.js`/`usageFormat.js` 统一口径，`usageState.js` 持有筛选、global health、event reconnect 与增量刷新；大 Blob 仅在请求详情按需读取。

**Tech Stack:** Vue 3 Composition API、Vue Router、Wails v3 bindings/events、Tailwind CSS 变量 token、Node built-in `node:test`、dayjs。

---

## 实施边界与服务契约

- 依赖 Phase 1 已生成 `frontend/bindings/cursor/internal/bridge/usageservice.js`。固定 16 方法：原 Dashboard/Session list+detail/Request list+detail/Artifact/Search/Settings get+update/Scan/Export/Delete/Health 13 个，加 `SetUsageAgentEnabled`、`SetUsageOTelEnabled`、`CheckUsagePriceCatalogUpdate`。
- 服务端事件只有 `usage:updated` 与 `usage:scan-progress`；payload 均不携带 raw。所有 raw 与认证值只可在用户打开 Request 详情的“原始数据”后取得，`usageApi` 禁止 `console.log` 此类返回值。
- 每个新 Vue/JS 文件不超过 300 行、每个函数不超过 50 行。颜色只使用 `bg-surface-*`、`text-ink-*`、`border-edge-*`、`bg-brand-*` 等既有 token，不写裸 hex 或 `rounded-*`。
- 主视图默认系统时区并显式传 `timezone`，时间边界传 UTC；UI 显示 capture level、价格覆盖、collector health、event reconnect、gap/freshness，未知费用为 `—`。

## 文件结构

| 文件 | 职责 |
|---|---|
| `frontend/src/services/usageApi.js` | generated binding 静态导入、dependency injection、raw 安全调用与 DTO 归一化 |
| `frontend/src/state/usageQuery.js` | 时间范围、筛选和 URL query 的纯函数 |
| `frontend/src/state/usageFormat.js` | token/金额/时长/状态/覆盖率格式化 |
| `frontend/src/state/usageState.js` | 单一筛选、Dashboard、global health/reconnect、scan 进度和事件订阅 |
| `frontend/src/views/UsageDashboard.vue` | `总览 / Sessions / Requests` 页内切换与共享状态 |
| `frontend/src/views/UsageSettings.vue` | 来源、OTel、价格、存储/数据、诊断五区 |
| `frontend/src/components/usage/*.vue` | 筛选、图表、列表、抽屉、详情六标签、设置区块 |
| `frontend/tests/usage*.test.mjs` | 无浏览器的筛选、格式、DTO 与状态回归测试 |

### Task 1: 建立可测试的筛选、格式与 API 边界

**Files:**
- Create: `frontend/src/state/usageQuery.js`, `frontend/src/state/usageFormat.js`, `frontend/src/services/usageApi.js`
- Test/setup: `frontend/tests/wailsSetup.mjs`, `frontend/tests/usageQuery.test.mjs`, `frontend/tests/usageFormat.test.mjs`, `frontend/tests/usageApi.test.mjs`

- [ ] **Step 1: 写失败测试并确认 generated binding 映射尚未接通。**

先创建 `frontend/tests/wailsSetup.mjs`；每条 Node test 命令必须 preload 它。该完整 shim 只满足 generated binding 的 import-time Wails runtime，不模拟业务调用：

```js
globalThis.window = {
  location: { origin: "http://127.0.0.1" }, _wails: {}, wails: { invoke() {} },
  addEventListener() {}, removeEventListener() {}, setInterval() { return 0; }, clearInterval() {},
  setTimeout() { return 0; }, clearTimeout() {},
};
globalThis.navigator ??= { userAgent: "node", vendor: "" };
globalThis.MouseEvent ??= class { constructor() { this.buttons = 0; } };
globalThis.CustomEvent ??= class { constructor(type) { this.type = type; } };
globalThis.document = {
  addEventListener() {}, createElement() { return {}; }, head: { appendChild() {} },
  documentElement: { addEventListener() {} },
};
globalThis.fetch = async () => ({ ok: false });
```

```js
import test from "node:test";
import assert from "node:assert/strict";
import { defaultUsageQuery, normalizeUsageQuery, rangeBounds } from "../src/state/usageQuery.js";
import { formatMoney, formatTokens } from "../src/state/usageFormat.js";
import { createUsageApi } from "../src/services/usageApi.js";

test("筛选使用 UTC 边界且未知费用不伪造零值", async () => {
  const query = normalizeUsageQuery({ range: "30d", tools: ["codex", "codex"], timezone: "Asia/Shanghai" });
  assert.deepEqual(query.tools, ["codex"]);
  assert.equal(formatMoney(null), "—");
  assert.equal(formatTokens(1250000), "1.25M");
  assert.equal(rangeBounds(defaultUsageQuery(new Date("2026-08-09T00:00:00Z"))).fromUTC.endsWith("Z"), true);
  const api = createUsageApi({ SetUsageAgentEnabled: async (v) => v });
  assert.equal(await api.setAgentEnabled(true), true);
});
```

Run: `cd frontend && node --import ./tests/wailsSetup.mjs -e 'import("./bindings/cursor/internal/bridge/usageservice.js")' && node --import ./tests/wailsSetup.mjs --test tests/usageQuery.test.mjs tests/usageFormat.test.mjs tests/usageApi.test.mjs`
Expected: binding import smoke exit 0；tests FAIL，业务模块尚不存在，而非缺失 browser globals。

- [x] **Step 2: 实现纯接口与真实 binding 包装。** 验收表：`usageQuery.js` 导出 default/normalize/range/params/route round-trip/delete scope，保留 timezone、pricingMode 与六类 filters；`usageFormat.js` 导出 token/money/duration/capture/coverage，null money 为 `—`；`usageApi.js` 顶层 `import * as generatedUsageBindings from "../../bindings/cursor/internal/bridge/usageservice.js"`，导出 `createUsageApi(bindings=generatedUsageBindings)` 与默认实例，逐字映射 16 方法且 artifact 零日志。`scan({sourceIDs,mode})` 仅接受 `scan|rebuild_index`；roots/aliases 只由 typed SettingsUpdate 传递，不使用 global fallback。

- [x] **Step 3: 通过测试。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageQuery.test.mjs tests/usageFormat.test.mjs tests/usageApi.test.mjs && npm run build`; Expected: 16 个 binding 逐字映射、Node fake 注入和 Vite 静态 import 全部 PASS；artifact 不记录 payload。

### Task 2: 用量状态、Wails 事件与主导航

**Files:**
- Create: `frontend/src/state/usageState.js`, `frontend/src/router/usageRoute.js`, `frontend/tests/usageState.test.mjs`
- Modify: `frontend/src/router/index.js:1-21`, `frontend/src/layouts/MainLayout.vue:19-32,230-273`

- [ ] **Step 1: 写状态机与 active-route 失败测试。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { createUsageStore } from "../src/state/usageState.js";
import { isUsageRoute } from "../src/router/usageRoute.js";

test("scan progress 与 usage 更新只刷新当前筛选", async () => {
  const calls = []; let flush;
  window.setTimeout = (fn, ms) => { assert.equal(ms, 150); flush = fn; return 7; };
  const store = createUsageStore({ dashboard: async (q) => { calls.push(q); return { kpis: [] }; } });
  await store.loadDashboard();
  store.applyScanProgress({ eventCursor: "7", sourceID: "codex", phase: "backfill", completed: 9, total: 10 });
  assert.equal(store.applyUsageUpdated({ eventCursor: "8", scope: "dashboard" }), true);
  assert.equal(store.applyUsageUpdated({ eventCursor: "8", scope: "dashboard" }), false);
  for (const eventCursor of ["9", "10", "9007199254740992", "9007199254740993"]) assert.equal(store.applyUsageUpdated({ eventCursor, scope: "dashboard" }), true);
  await flush();
  assert.equal(store.scanProgress.codex.completed, 9);
  assert.equal(calls.length, 2);
});
test("mount 与断线重连都 full refresh，并在 dispose 释放资源", async () => {
  let subscriptions = 0, unsubscriptions = 0, cleared = 0, healthCalls = 0, dashboardLoads = 0;
  window.setInterval = (_fn, ms) => { assert.equal(ms, 5000); return 42; };
  window.clearInterval = (id) => { assert.equal(id, 42); cleared += 1; };
  const eventBus = { subscribe: () => { subscriptions += 1; return () => { unsubscriptions += 1; }; } };
  const api = { health: async () => ({ agent: { ipcConnected: healthCalls++ > 0 } }), dashboard: async () => { dashboardLoads += 1; return {}; } };
  const store = createUsageStore(api, eventBus); await store.mount();
  assert.deepEqual([store.eventConnection, subscriptions, dashboardLoads], ["disconnected", 2, 1]);
  await store.refreshConnection(); assert.deepEqual([store.eventConnection, subscriptions, dashboardLoads], ["connected", 4, 2]);
  store.dispose(); assert.deepEqual([unsubscriptions, cleared], [4, 1]);
  assert.equal(isUsageRoute({ path: "/usage/requests/r1" }), true);
});
```

Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageState.test.mjs`; Expected: FAIL，store 不存在。

- [x] **Step 2: 实现状态和路由。** 两种 Wails event 是 best-effort invalidation；bridge 自行重连。十进制 cursor 用 `BigInt` 比较并忽略旧值；updated 150ms collapse，scan-progress 每 source 最新。`mount` 必做 Dashboard+active-pane full query；5s window interval 与手动 `refreshConnection` 都 poll Health，任一首次观察 disconnected→connected 时再 full query 一次，以补错过的 invalidation。refresh 只重订阅/查 Health，不调用第17 API。router 注册三个 routes，MainLayout strip 显示 agent/reconnect/freshness/gap。

Public state 固定为 `query/dashboard/health/scanProgress/eventConnection/activePane/loading/error`；public actions 固定为 `mount/setQuery/loadDashboard/loadHealth/refreshConnection/applyUsageUpdated/applyScanProgress/dispose`。Vue `onMounted` await mount；`dispose` 各 unsubscribe 一次并清 interval/debounce timeout，`onUnmounted` 必调。

- [x] **Step 3: 通过状态测试与前端构建。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageState.test.mjs && npm run build`; Expected: PASS，三个 Usage routes 被编译且详情 route 的 nav active。

### Task 3: 页头动作、KPI、趋势/排行、热力图与双列表 Bucket 抽屉

**Files:**
- Create: `frontend/src/views/UsageDashboard.vue`, `frontend/src/state/usageDashboard.js`, `frontend/src/components/usage/UsageHeaderActions.vue`, `frontend/src/components/usage/UsageFilters.vue`, `frontend/src/components/usage/UsageKpiGrid.vue`, `frontend/src/components/usage/UsageTrend.vue`, `frontend/src/components/usage/UsageHeatmap.vue`, `frontend/src/components/usage/UsageRankings.vue`, `frontend/src/components/usage/UsageBucketDrawer.vue`
- Test: `frontend/tests/usageQuery.test.mjs`, `frontend/tests/usageDashboard.test.mjs`

- [ ] **Step 1: 扩写失败测试，断言同一 query 被所有下钻使用。**

```js
import { toUsageParams } from "../src/state/usageQuery.js";
import { bucketQueries, headerActionMethod, rankingKinds } from "../src/state/usageDashboard.js";
test("bucket 下钻保留 timezone、工具、模型、项目、终端和 capture level", () => {
  const params = toUsageParams({ range: "custom", timezone: "Asia/Shanghai", pricingMode: "current", fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z",
    tools: ["claude-code"], models: ["claude-sonnet"], projects: ["p"], terminals: ["t"], captureLevels: ["transport_full"] });
  assert.equal(params.tools[0], "claude-code");
  assert.equal(params.captureLevels[0], "transport_full"); assert.equal(params.timezone, "Asia/Shanghai"); assert.equal(params.pricingMode, "current");
  const down = bucketQueries(params, { bucketStartUTC: params.fromUTC, bucketEndUTC: params.toUTC });
  assert.deepEqual(down.sessions, down.requests);
  assert.deepEqual(rankingKinds(), ["tools", "models", "projects"]);
  assert.deepEqual([headerActionMethod("scan"), headerActionMethod("export")], ["RunUsageScan", "ExportUsage"]);
});
```

- [x] **Step 2: 实现总览组件。** 页头固定“立即扫描 / 导出当前筛选 / 用量设置”；Relay 不可切换。Filters 含 snapshot/current 官方价临时视图，切换只改 query、不覆盖历史。KPI、Trend/Heatmap/Rankings 仅消费服务端 DTO，排行固定工具/模型/项目并可下钻。图表 emit bucket identity；Drawer 并发查 Sessions+Requests，分区展示，任一失败不隐藏另一列表。

```vue
<UsageFilters :model-value="store.query.value" @update:model-value="store.setQuery" />
<UsageKpiGrid :kpis="store.dashboard.value?.kpis ?? []" />
<UsageTrend :buckets="store.dashboard.value?.dailyBuckets ?? []" @open-bucket="bucket = $event" />
<UsageRankings :rankings="store.dashboard.value?.rankings ?? {}" @open-filter="store.setQuery" />
<UsageBucketDrawer :open="Boolean(bucket)" :query="store.query.value" :bucket-start="bucket" @close="bucket = null" />
```

- [x] **Step 3: 验证。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageQuery.test.mjs tests/usageDashboard.test.mjs && npm run build`; Expected: PASS；header 三动作、三类排行与 Bucket 的 Sessions+Requests 均使用同一 query；无裸 hex/`rounded-`。

### Task 4: Sessions Explorer 与 Session 下钻

**Files:**
- Create: `frontend/src/components/usage/UsageSessions.vue`, `frontend/src/components/usage/UsageSessionPanel.vue`, `frontend/src/components/usage/usageRows.js`, `frontend/tests/usageSessionRows.test.mjs`
- Modify: `frontend/src/views/UsageDashboard.vue`

- [ ] **Step 1: 写行归一化失败测试。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { sessionRow } from "../src/components/usage/usageRows.js";
test("Session 行保留 native identity、父边与捕获等级", () => {
  assert.deepEqual(sessionRow({ id: "s1", sourceTool: "codex", nativeSessionID: "n1", parentID: "p1", captureLevel: "session_only" }),
    { id: "s1", source: "codex", nativeID: "n1", parentID: "p1", captureLevel: "session_only" });
});
```

- [x] **Step 2: 实现 `usageRows.js` 与两个组件。** `UsageSessions` 将共享 query 与分页参数传给 `ListUsageSessions`，显示项目、模型、起止、总/活跃时长、token、费用、capture level、parent edge；选中行调用 `GetUsageSession(id)`。`UsageSessionPanel` 显示 timeline、消息/工具统计和父子链接；历史仅有 `session_only` 时明确显示“不含请求明细”，不虚构 request。

- [x] **Step 3: 验证。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageSessionRows.test.mjs && npm run build`; Expected: PASS，切换 `Sessions` 后仅发 Session 查询。

### Task 5: Requests Explorer、全文检索与 URL 可分享筛选

**Files:**
- Create: `frontend/src/components/usage/UsageRequests.vue`, `frontend/src/components/usage/UsageSearchBox.vue`, `frontend/tests/usageRows.test.mjs`
- Modify: `frontend/src/views/UsageDashboard.vue`

- [ ] **Step 1: 写失败测试。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { requestRow } from "../src/components/usage/usageRows.js";
test("逻辑请求计一次而 billable attempts 可多次", () => {
  const row = requestRow({ id: "r1", attemptCount: 3, status: "failed", estimatedCost: null });
  assert.equal(row.requestCount, 1);
  assert.equal(row.attemptCount, 3);
  assert.equal(row.costText, "—");
});
```

- [x] **Step 2: 实现检索与请求列表。** 搜索框 250ms debounce，空关键字调用 `ListUsageRequests(query)`，非空调用 `SearchUsage({...query,text})`；结果标注命中字段（prompt/response/tool/header/error/raw JSON/二进制元数据），不预取 artifact。列表显示逻辑请求、attempt 数、状态、延迟、模型、成本、capture level；筛选变化调用 `router.replace({query:queryToRoute(query)})`，启动时用 `queryFromRoute(route.query)` 恢复。

- [x] **Step 3: 验证。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageRows.test.mjs tests/usageQuery.test.mjs && npm run build`; Expected: PASS，搜索与普通列表各只调用一个数据入口。

### Task 6: 请求详情六标签与按需 Raw Artifact

**Files:**
- Create: `frontend/src/views/UsageRequestDetail.vue`, `frontend/src/components/usage/RequestOverview.vue`, `frontend/src/components/usage/RequestConversation.vue`, `frontend/src/components/usage/RequestTools.vue`, `frontend/src/components/usage/RequestStream.vue`, `frontend/src/components/usage/RequestRaw.vue`, `frontend/src/components/usage/RequestCost.vue`, `frontend/src/components/usage/requestArtifacts.js`, `frontend/tests/usageArtifact.test.mjs`
- Modify: `frontend/src/router/index.js`, `frontend/src/components/usage/UsageRequests.vue`, `frontend/src/components/usage/UsageBucketDrawer.vue`

- [ ] **Step 1: 写 artifact 惰性读取失败测试。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { createArtifactLoader } from "../src/components/usage/requestArtifacts.js";
test("raw 标签激活前不读取 artifact，且同 ID 只读取一次", async () => {
  let calls = 0; const load = createArtifactLoader(async () => { calls += 1; return { text: "secret" }; });
  assert.equal(calls, 0); await load.open("a1"); await load.open("a1"); assert.equal(calls, 1);
});
```

- [x] **Step 2: 实现详情。** 路由 `/usage/requests/:id`；先 `GetUsageRequest(id)`，六标签固定为“概览、对话、工具、流事件、原始数据、费用”。`RequestRaw` 才用 `GetUsageArtifact(id)`，复制/下载仅针对当前 artifact；显示 Relay/OTel/transcript provenance、headers/auth/body/SSE/WS 的 artifact metadata。费用标签展示每 attempt 的 pricing snapshot、token 分量、公式、未知价格原因。所有 attempt 保留，逻辑 request 指标仍为 1。

- [x] **Step 3: 验证。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageArtifact.test.mjs && npm run build`; Expected: PASS，详情初次加载不调用 `GetUsageArtifact`。

### Task 7: 用量设置、扫描进度、导出与删除

**Files:**
- Create: `frontend/src/views/UsageSettings.vue`, `frontend/src/state/usageSettings.js`, `frontend/src/components/usage/UsageSourcesSettings.vue`, `frontend/src/components/usage/UsageOtelSettings.vue`, `frontend/src/components/usage/UsagePricingSettings.vue`, `frontend/src/components/usage/UsageStorageSettings.vue`, `frontend/src/components/usage/UsageDiagnostics.vue`, `frontend/tests/usageSettings.test.mjs`

- [ ] **Step 1: 写失败测试。**

```js
import test from "node:test";
import assert from "node:assert/strict";
import { deleteScope } from "../src/state/usageQuery.js";
import { sourceControl, settingMethod, scanRequest, normalizeRoots } from "../src/state/usageSettings.js";
test("删除只传 CursorHub identity，永不包含源文件路径", () => {
  assert.deepEqual(deleteScope(["request:r1", "session:s1"]), { identities: ["request:r1", "session:s1"] });
});
test("Relay 只读且三个独立动作命中固定 bridge", () => {
  assert.deepEqual(sourceControl("relay"), { readOnly: true, toggle: null });
  assert.equal(sourceControl("claude").toggle, "UpdateUsageSettings");
  assert.deepEqual([settingMethod("agent"), settingMethod("otel"), settingMethod("price")],
    ["SetUsageAgentEnabled", "SetUsageOTelEnabled", "CheckUsagePriceCatalogUpdate"]);
  assert.deepEqual(scanRequest("rebuild_index"), { sourceIDs: [], mode: "rebuild_index" });
  assert.deepEqual(normalizeRoots("claude", ["/a", "/a", "/b"]), ["/a", "/b"]);
});
```

- [x] **Step 2: 实现五区设置。** Relay 只读；Claude/Codex 有 enable、auto/custom roots、last success 与 discovered/imported/deduplicated/skipped counters，保存走 typed UpdateSettings。Agent 提供 portable cleanup/重装。OTel 用专用 setter。Pricing 显示 catalog current prices/official URLs/未知队列，alias editor 只能选 catalog model，手动检查用专用 API；current view 是 query。Storage 支持导出/删除与 `RunUsageScan({sourceIDs:[],mode:"rebuild_index"})`；Diagnostics 显示 scan/health/gaps。

- [x] **Step 3: 验证。** Run: `cd frontend && node --import ./tests/wailsSetup.mjs --test tests/usageSettings.test.mjs && npm run build`; Expected: PASS，Relay 无 setter；Claude/Codex、agent、OTel、price update 分别只调用指定 bridge 方法；卸载态可重装。

### Task 8: i18n、加载/错误/空态与全量回归

**Files:**
- Modify: `frontend/src/i18n/locales/en-US.json`, `frontend/src/i18n/locales/ja-JP.json`, `frontend/src/i18n/locales/ru-RU.json`
- Generated by build only: `frontend/src/i18n/generated/catalog.json`（禁止手改或加入人工 patch）
- Test: `frontend/tests/usageQuery.test.mjs`, `usageFormat.test.mjs`, `usageApi.test.mjs`, `usageState.test.mjs`, `usageDashboard.test.mjs`, `usageSessionRows.test.mjs`, `usageRows.test.mjs`, `usageArtifact.test.mjs`, `usageSettings.test.mjs`

- [x] **Step 1: 以中文源文案触发扫描，补齐三种 locale。** 运行 `npm run build` 扫描并生成 catalog，再只编辑三份 locale 补完整翻译，再次 `npm run build`；catalog 全程只由 generator 写。所有 pane：初载 skeleton、增量刷新保留旧数据、错误卡可重试、空态说明边界；scan progress 显示 source/phase/完成数/总数/lastError。

- [x] **Step 2: 运行前端验证。**

```bash
cd frontend
node --import ./tests/wailsSetup.mjs --test tests/usageQuery.test.mjs tests/usageFormat.test.mjs tests/usageApi.test.mjs tests/usageState.test.mjs tests/usageDashboard.test.mjs tests/usageSessionRows.test.mjs tests/usageRows.test.mjs tests/usageArtifact.test.mjs tests/usageSettings.test.mjs
npm run build
if grep -nE '": *""' src/i18n/locales/{en-US,ja-JP,ru-RU}.json; then exit 1; fi
git -C .. diff --check
```

Expected: 全部 Node tests PASS；Vite build 退出 0；grep 无输出且 exit 0；diff 检查无输出；catalog 的 diff 只来自 build generator。

- [ ] **Step 3: 做人工桌面 smoke。** 启动 Wails app，依次打开 `/usage`、切换三 pane、点击一条 Bucket、打开一条 Request 的六个标签、输入全文搜索、进入设置运行一次 Claude/Codex scan、导出当前 7D 筛选、确认删除一条测试 identity；记录截图及终端输出。验收：UI 不出现原始 payload，直到用户点“原始数据”；任意 scan/导出/删除失败仅显示错误，relay 请求持续可用。

## 完成定义

1. Dashboard、Session、Request、Bucket、导出使用同一 `UsageQuery` 口径；所有数字能下钻到可用证据或明确的 capture-level 边界。
2. 列表永不预加载 raw；raw、headers 与认证仅从详情的用户动作读取，API wrapper 不记录其内容。
3. 关闭来源保留既有历史；删除只影响 CursorHub facts/FTS/Blob 引用，并经 Phase 1 tombstone 阻止再导入。
4. 9 个纯前端测试、`yarn build`、三语无空翻译、generated catalog 来源检查、`git diff --check` 与 desktop smoke 均有证据后，才能提交 Phase 2。
