import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { toUsageParams } from "../src/state/usageQuery.js";
import {
  bucketGaps,
  drawerHealth,
  bucketKnownText,
  chartBucket,
  bucketQueries,
  createDashboardRouteSync,
  createRefreshRevision,
  createBucketLoader,
  dashboardRouteQuery,
  dashboardRouteState,
  emptyBucketResult,
  heatmapBucket,
  headerActionMethod,
  matchingPaneResult,
  rankingKinds,
  heatmapDateKey,
  heatmapGridCells,
  rankingTokenTotal,
  scanRequest,
  exportRequest,
  transportFilter,
} from "../src/state/usageDashboard.js";

const bucket = {
  bucketStartUTC: "2026-08-01T00:00:00Z",
  bucketEndUTC: "2026-08-02T00:00:00Z",
  timezone: "Asia/Shanghai",
  aggregationVersion: "v1",
};

function params() {
  return toUsageParams({
    range: "custom",
    timezone: "Asia/Shanghai",
    pricingMode: "current",
    fromUTC: bucket.bucketStartUTC,
    toUTC: bucket.bucketEndUTC,
    tools: ["claude-code"],
    models: ["claude-sonnet"],
    projects: ["p"],
    terminals: ["t"],
    captureLevels: ["transport_full"],
  });
}

test("bucket 下钻保留 timezone、筛选和 aggregation version", () => {
  const down = bucketQueries(params(), bucket);

  assert.deepEqual(down.sessions.filter, down.requests.filter);
  assert.equal(down.sessions.cursor, "");
  assert.equal(down.requests.cursor, "");
  assert.equal(down.sessions.limit, 100);
  assert.equal(down.requests.limit, 100);
  assert.equal(down.sessions.aggregationVersion, "v1");
  assert.equal(down.requests.aggregationVersion, "v1");
  assert.equal(down.sessions.filter.fromUTC, bucket.bucketStartUTC);
  assert.equal(down.sessions.filter.toUTC, bucket.bucketEndUTC);
  assert.equal(down.sessions.filter.timezone, "Asia/Shanghai");
  assert.equal(down.sessions.filter.pricingMode, "current");
  assert.equal(down.sessions.filter.tools[0], "claude-code");
  assert.equal(down.sessions.filter.captureLevels[0], "transport_full");
  assert.equal("range" in down.sessions.filter, false);
  assert.equal("aggregationVersion" in down.sessions.filter, false);
  assert.deepEqual(rankingKinds(), ["tools", "models", "projects"]);
  assert.deepEqual(
    [headerActionMethod("scan"), headerActionMethod("export"), headerActionMethod("settings")],
    ["RunUsageScan", "ExportUsage", null],
  );
});

test("热力图点击以服务端小时边界下钻，并仅合并该小时的半小时缺口", () => {
  const cell = {
    startAt: "2026-08-01T00:00:00Z",
    endAt: "2026-08-01T01:00:00Z",
    timezone: "Asia/Shanghai",
    aggregationVersion: "hour-v1",
    priceCoverage: { pricedAttempts: 2, totalAttempts: 3 },
  };
  const detail = heatmapBucket(cell, [
    { startAt: "2026-08-01T00:00:00Z", endAt: "2026-08-01T00:30:00Z", gaps: [{ id: "first" }] },
    { startAt: "2026-08-01T00:30:00Z", endAt: "2026-08-01T01:00:00Z", gaps: [{ id: "second" }] },
    { startAt: "2026-08-01T01:00:00Z", endAt: "2026-08-01T01:30:00Z", gaps: [{ id: "next-hour" }] },
  ]);

  assert.equal(detail.bucketStartUTC, cell.startAt);
  assert.equal(detail.bucketEndUTC, cell.endAt);
  assert.equal(detail.aggregationVersion, "hour-v1");
  assert.deepEqual(detail.priceCoverage, cell.priceCoverage);
  assert.deepEqual(detail.gaps.map((gap) => gap.id), ["first", "second"]);
});

test("抽屉空状态清除旧行，未知 known 字段不显示为已知", () => {
  const first = emptyBucketResult();
  const second = emptyBucketResult();
  first.sessions.items.push({ id: "old" });

  assert.deepEqual(second.sessions.items, []);
  assert.equal(bucketKnownText({}), "聚合状态未知");
  assert.equal(bucketKnownText({ known: true }), "聚合字段已知");
  assert.equal(bucketKnownText({ known: false }), "含未知聚合字段");
});

test("Dashboard 路由持久化筛选、窗格和 Requests 搜索词", () => {
  const route = dashboardRouteQuery(params(), "requests", "latency spike");
  const restored = dashboardRouteState(route);

  assert.equal(route.pane, "requests");
  assert.equal(route.search, "latency spike");
  assert.equal(restored.pane, "requests");
  assert.equal(restored.search, "latency spike");
  assert.equal(restored.query.pricingMode, "current");
  assert.deepEqual(restored.query.tools, ["claude-code"]);
});

test("缓存 pane result 仅在筛选指纹仍匹配时可见", () => {
  const result = { items: [{ id: "from-a" }] };
  const keyA = JSON.stringify(dashboardRouteQuery(params()));
  const keyB = JSON.stringify(dashboardRouteQuery({ ...params(), models: ["claude-opus"] }));

  assert.equal(matchingPaneResult(result, keyA, keyA), result);
  assert.equal(matchingPaneResult(result, keyA, keyB), null);
});

test("Dashboard route owner 在 Requests、筛选与前进后退时不产生 replace 风暴", () => {
  const initial = dashboardRouteQuery(params(), "overview", "");
  const sync = createDashboardRouteSync(initial);
  const replaces = [];
  const replace = (query) => { replaces.push(query); sync.applyRoute(query); };

  const enteredRequests = sync.update(params(), "requests", "");
  if (enteredRequests) replace(enteredRequests);
  const filtered = sync.update({ ...params(), models: ["claude-opus"] }, "requests", "latency");
  if (filtered) replace(filtered);

  const back = sync.applyRoute(initial);
  assert.equal(back.changed, true);
  assert.equal(sync.update(back.state.query, back.state.pane, back.state.search), null);
  const forward = sync.applyRoute(filtered);
  assert.equal(forward.changed, true);
  assert.equal(sync.update(forward.state.query, forward.state.pane, forward.state.search), null);
  assert.equal(replaces.length, 2);
});

test("Requests 的 open 与 navigate 由 Dashboard 单次路由协调", async () => {
  const source = await readFile(new URL("../src/views/UsageDashboard.vue", import.meta.url), "utf8");

  assert.match(source, /@open="queueRequest"/);
  assert.match(source, /@navigate="navigate"/);
  assert.match(source, /:pane-result="sessionsPaneResult" :refresh-revision="sessionsRefreshRevision"/);
  assert.match(source, /:pane-result="requestsPaneResult" :refresh-revision="requestsRefreshRevision"/);
  assert.match(source, /watch\(\(\) => store\.sessions, \(result\) => recordResultQuery/);
  assert.match(source, /watch\(\(\) => store\.requests, \(result\) => recordResultQuery/);
});

test("Dashboard 独占 query ownership 并监听浏览器前进后退", async () => {
  const source = await readFile(new URL("../src/views/UsageDashboard.vue", import.meta.url), "utf8");

  assert.match(source, /createDashboardRouteSync/);
  assert.match(source, /watch\(\(\) => route\.query/);
  assert.doesNotMatch(source, /:route-query=/);
  assert.doesNotMatch(source, /@update:query=/);
});

test("导出会分页下载 ExportUsage 返回的 artifact，并反馈进度和已保存状态", async () => {
  const source = await readFile(new URL("../src/views/UsageDashboard.vue", import.meta.url), "utf8");

  assert.match(source, /createArtifactLoader\(api\.artifact\)/);
  assert.match(source, /exportArtifacts\.download\(artifact\.id/);
  assert.match(source, /exportProgress/);
  assert.match(source, /exportStatus/);
  assert.match(source, /downloadExport/);
});

test("Bucket drawer 并发加载双列表并保留独立失败与 gap", async () => {
  const started = [];
  let releaseSessions;
  let releaseRequests;
  const sessions = new Promise((resolve) => { releaseSessions = resolve; });
  const requests = new Promise((resolve) => { releaseRequests = resolve; });
  const loader = createBucketLoader({
    sessions: (query) => { started.push(["sessions", query]); return sessions; },
    requests: (query) => { started.push(["requests", query]); return requests; },
  });

  const pending = loader.load(params(), { ...bucket, gaps: [{ sourceId: "codex" }] });
  assert.equal(started.length, 2);
  assert.deepEqual(started[0][1].filter, started[1][1].filter);
  releaseSessions({ items: [{ id: "session-1" }] });
  releaseRequests(Promise.reject(new Error("requests offline")));

  const result = await pending;
  assert.deepEqual(result.sessions.items, [{ id: "session-1" }]);
  assert.equal(result.sessions.error, "");
  assert.deepEqual(result.requests.items, []);
  assert.equal(result.requests.error, "requests offline");
  assert.deepEqual(result.gaps, [{ sourceId: "codex" }]);
});

test("热力图按单元格指定时区分组，排行只展示服务端 token 分量", () => {
  assert.equal(heatmapDateKey("2026-08-08T16:30:00Z", "Asia/Shanghai"), "2026-08-09");
  assert.equal(heatmapDateKey("2026-08-08T16:30:00Z", "America/Los_Angeles"), "2026-08-08");
  assert.equal(rankingTokenTotal({ inputNonCached: 4, inputCacheRead: 3, outputNonReasoning: 2 }), 9);
  assert.equal(rankingTokenTotal({}), null);
});

test("热力图按 hour 固定列，DST 回拨小时保留同列实例", () => {
  const rows = heatmapGridCells([
    { startAt: "2026-10-25T01:30:00Z", timezone: "Europe/Berlin", hour: 2 },
    { startAt: "2026-10-25T00:30:00Z", timezone: "Europe/Berlin", hour: 2 },
    { startAt: "2026-10-25T06:30:00Z", timezone: "Europe/Berlin", hour: 7 },
  ]);
  const cells = rows[0][1];

  assert.deepEqual(cells.map((cell) => [cell.gridColumn, cell.hourInstance, cell.hourCount]), [
    [4, 1, 2], [4, 2, 2], [9, 1, 1],
  ]);
});

test("Trend 与 Drawer 提供键盘、焦点和卸载失效保护", async () => {
  const [trend, drawer] = await Promise.all([
    readFile(new URL("../src/components/usage/UsageTrend.vue", import.meta.url), "utf8"),
    readFile(new URL("../src/components/usage/UsageBucketDrawer.vue", import.meta.url), "utf8"),
  ]);

  assert.match(trend, /tabindex="0"/);
  assert.match(trend, /@keydown="openPoint/);
  assert.match(drawer, /onBeforeUnmount/);
  assert.match(drawer, /function trapFocus/);
  assert.match(drawer, /@keydown="trapFocus"/);
  assert.match(drawer, /summary\?\.session/);
  assert.match(drawer, /summary\?\.request/);
});

test("KPI 标签覆盖服务端 snake_case 指标", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageKpiGrid.vue", import.meta.url), "utf8");
  for (const key of ["estimated_cost_micro_usd", "tokens", "active_seconds", "total_tokens", "p95_latency_millis"]) {
    assert.match(source, new RegExp(`${key}:\\s*"[^"_]+`));
  }
});

test("扫描、导出和 bucket gaps 使用服务契约的包裹参数", () => {
  assert.deepEqual(scanRequest(), { sourceIDs: [], mode: "scan" });
  assert.deepEqual(exportRequest(params()), { filter: transportFilter(params()), format: "csv" });

  const gapQuery = { ...params(), projects: [], models: [], terminals: [], captureLevels: [] };
  const gaps = bucketGaps(bucket, {
    gaps: [
      { id: "in", sourceId: "claude-code", from: "2026-08-01T08:00:00Z", to: "2026-08-01T09:00:00Z" },
      { id: "source", sourceId: "codex", from: "2026-08-01T08:00:00Z", to: "2026-08-01T09:00:00Z" },
      { id: "time", sourceId: "claude-code", from: "2026-08-03T08:00:00Z", to: "2026-08-03T09:00:00Z" },
    ],
  }, gapQuery);
  assert.deepEqual(gaps.map((gap) => gap.id), ["in"]);
  assert.deepEqual(bucketGaps(bucket, { gaps: [{ id: "unscoped", sourceId: "claude-code", from: bucket.bucketStartUTC, to: bucket.bucketEndUTC }] }, params()), []);
});

test("抽屉优先使用最新 Health，使五秒轮询发现的新缺口立即可见", () => {
  const query = { ...params(), projects: [], models: [], terminals: [], captureLevels: [] };
  const dashboardHealth = { gaps: [{ id: "old", sourceId: "claude-code", from: bucket.bucketStartUTC, to: bucket.bucketEndUTC }] };
  const refreshedHealth = { gaps: [{ id: "fresh", sourceId: "claude-code", from: bucket.bucketStartUTC, to: bucket.bucketEndUTC }] };

  assert.deepEqual(bucketGaps(bucket, drawerHealth(refreshedHealth, dashboardHealth), query).map((gap) => gap.id), ["fresh"]);
  assert.equal(drawerHealth(null, dashboardHealth), dashboardHealth);
});

test("Requests 刷新版本仅跟随 pane 结果替换，不被扫描进度 cursor 触发", () => {
  const revision = createRefreshRevision();
  const first = { items: [] };
  const reconnected = { items: [] };
  let current = revision(null, null);
  let searches = 0;
  const refresh = (result, cursor) => {
    const next = revision(result, cursor);
    if (next !== current) { current = next; searches += 1; }
  };

  refresh(null, "scan-progress-1");
  refresh(null, "scan-progress-2");
  assert.equal(searches, 0);
  refresh(first, "usage-updated");
  assert.equal(searches, 1);
  refresh(reconnected, "usage-updated");
  assert.equal(searches, 2);
});


test("图表下钻保留服务端覆盖率、known 与局部 gaps", () => {
  assert.deepEqual(chartBucket({
    startAt: bucket.bucketStartUTC,
    endAt: bucket.bucketEndUTC,
    timezone: bucket.timezone,
    aggregationVersion: bucket.aggregationVersion,
    priceCoverage: { pricedAttempts: 1, totalAttempts: 2 },
    known: false,
    gaps: [{ id: "bucket-gap" }],
  }), {
    bucketStartUTC: bucket.bucketStartUTC,
    bucketEndUTC: bucket.bucketEndUTC,
    timezone: bucket.timezone,
    aggregationVersion: bucket.aggregationVersion,
    priceCoverage: { pricedAttempts: 1, totalAttempts: 2 },
    known: false,
    gaps: [{ id: "bucket-gap" }],
  });
});
