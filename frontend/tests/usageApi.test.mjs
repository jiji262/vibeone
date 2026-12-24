import { WAILS_TEST_ORIGIN } from "./wailsSetup.mjs";
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { createUsageApi } from "../src/services/usageApi.js";

const usageApiPath = fileURLToPath(new URL("../src/services/usageApi.js", import.meta.url));

const methodCases = [
  ["dashboard", "GetUsageDashboard", [{ range: "7d" }]],
  ["sessions", "ListUsageSessions", [{ filter: { range: "7d" }, cursor: "session-cursor", limit: 20 }]],
  ["session", "GetUsageSession", ["session-1"]],
  ["requests", "ListUsageRequests", [{ filter: { range: "7d" }, cursor: "request-cursor", limit: 30 }]],
  ["request", "GetUsageRequest", ["request-1"]],
  ["artifact", "GetUsageArtifact", [{ id: "artifact-1", offset: 8, limit: 1024 }]],
  ["search", "SearchUsage", [{ text: "needle" }]],
  ["settings", "GetUsageSettings", []],
  ["saveSettings", "UpdateUsageSettings", [{ enabled: true }]],
  ["scan", "RunUsageScan", [{ sourceIDs: ["codex"], mode: "scan" }]],
  ["scanStatus", "GetUsageScanStatus", ["queue-1"]],
  ["exportData", "ExportUsage", [{ filter: { range: "7d" }, format: "json" }]],
  ["saveExport", "SaveUsageExport", [`sha256:${"a".repeat(64)}`]],
  ["saveAnnualFile", "SaveUsageAnnualFile", [{ kind: "rings", year: 2026, images: ["aGk="], links: [] }]],
  ["remove", "DeleteUsage", [{ identities: ["request:r1"] }]],
  ["removeLegacyDatabase", "RemoveUsageLegacyDatabase", []],
  ["health", "GetUsageHealth", []],
  ["setAgentEnabled", "SetUsageAgentEnabled", [true]],
  ["setOTelEnabled", "SetUsageOTelEnabled", [false]],
  ["checkPriceCatalogUpdate", "CheckUsagePriceCatalogUpdate", []],
  ["updateCommunityPrices", "UpdateUsageCommunityPrices", []],
  ["communityPriceNotice", "GetUsageCommunityPriceNotice", []],
];

test("Wails test setup 固定浏览器 origin", () => {
  assert.equal(window.location.origin, WAILS_TEST_ORIGIN);
  assert.equal(typeof window.addEventListener, "function");
  assert.equal(typeof window.removeEventListener, "function");
  assert.equal(typeof window.setInterval, "function");
  assert.equal(typeof window.clearInterval, "function");
  assert.equal(typeof document.createElement, "function");
  assert.equal(typeof window._wails, "object");
  assert.equal(typeof window.wails.invoke, "function");
});

test("生产模块顶层静态导入 generated UsageService binding", () => {
  const source = readFileSync(usageApiPath, "utf8");
  assert.match(source, /import \* as generatedUsageBindings from "\.\.\/\.\.\/bindings\/cursor\/internal\/bridge\/usageservice\.js"/);
  assert.doesNotMatch(source, /import\(/);
});

test("UsageService 的 22 个方法逐字映射且透传参数", async () => {
  const calls = [];
  const api = createUsageApi(Object.fromEntries(methodCases.map(([, method]) => [method, (...args) => {
    calls.push([method, args]);
    return Promise.resolve({ method, args });
  }])));
  for (const [apiMethod, bindingMethod, args] of methodCases) {
    const result = await api[apiMethod](...args);
    assert.equal(result.method, bindingMethod);
    assert.deepEqual(result.args, args);
  }
  assert.deepEqual(calls.map(([method]) => method), methodCases.map(([, method]) => method));
});

test("年度回顾:查询只带年份与时区,结果缺列表时补空,保存时传不进路径和网址", async () => {
  const calls = [];
  const api = createUsageApi({
    GetUsageAnnualSummary: async (query) => { calls.push(query); return { year: 2026, days: null, models: [{ key: "m" }] }; },
    SaveUsageAnnualFile: async (file) => { calls.push(file); return ""; },
  });
  const summary = await api.annualSummary({ year: 2026, timezone: "Asia/Shanghai", projects: ["x"] });
  assert.deepEqual(summary, { year: 2026, days: [], weekdayHours: [], models: [{ key: "m" }], tools: [] });
  const area = { page: 1, left: 0.1, top: 0.2, width: 0.3, height: 0.4 };
  await api.saveAnnualFile({ kind: "report-pdf", year: 2026, images: ["aGk="], links: [{ ...area, url: "https://example.com" }], path: "/etc/passwd" });
  assert.deepEqual(calls, [{ year: 2026, timezone: "Asia/Shanghai" }, { kind: "report-pdf", year: 2026, images: ["aGk="], links: [area] }]);
  await assert.rejects(async () => api.annualSummary({ year: "2026", timezone: "UTC" }), TypeError);
  await assert.rejects(async () => api.annualSummary({ year: 2026, timezone: "" }), TypeError);
  const valid = { kind: "rings", year: 2026, images: ["a"], links: [] };
  for (const wrong of [{ kind: "../x" }, { kind: "report" }, { images: [] }, { images: [""] }, { images: "a" }, { links: null }]) {
    assert.throws(() => api.saveAnnualFile({ ...valid, ...wrong }), TypeError);
  }
});

test("列表与聚合 DTO 对异常 shape 返回安全默认值，详情和 artifact 保持原样", async () => {
  const detail = { id: "request-1", raw: "keep" };
  const artifact = { text: "secret" };
  const api = createUsageApi({
    ListUsageSessions: async () => null,
    ListUsageRequests: async () => ({ items: "bad", nextCursor: 3 }),
    SearchUsage: async () => undefined,
    GetUsageDashboard: async () => null,
    GetUsageHealth: async () => "bad",
    GetUsageSettings: async () => null,
    GetUsageRequest: async () => detail,
    GetUsageArtifact: async () => artifact,
  });
  assert.deepEqual(await api.sessions({ filter: {} }), { items: [], nextCursor: "" });
  assert.deepEqual(await api.requests({ filter: {} }), { items: [], nextCursor: "" });
  assert.deepEqual(await api.search({}), { items: [], nextCursor: "" });
  assert.deepEqual(await api.dashboard({}), { kpis: [], dailyBuckets: [], heatmap: [], thirtyMinuteBuckets: [], rankings: [] });
  assert.deepEqual(await api.health(), { sources: [], gaps: [] });
  assert.deepEqual(await api.settings(), { sources: {} });
  assert.equal(await api.request("request-1"), detail);
  assert.equal(await api.artifact({ id: "artifact-1" }), artifact);
});

test("factory 保留显式 bindings 注入，不依赖默认 generated module", async () => {
  const api = createUsageApi({ GetUsageHealth: async () => ({ running: true }) });
  assert.deepEqual(await api.health(), { running: true, sources: [], gaps: [] });
});

test("scan、export 和列表强制使用 Go wire shape", async () => {
  const calls = [];
  const api = createUsageApi({
    RunUsageScan: async (value) => calls.push(["scan", value]),
    GetUsageScanStatus: async (value) => calls.push(["scan-status", value]),
    ExportUsage: async (value) => calls.push(["export", value]),
    ListUsageSessions: async (value) => calls.push(["sessions", value]),
    ListUsageRequests: async (value) => calls.push(["requests", value]),
  });
  await api.scan({ sourceIDs: ["codex"], mode: "rebuild_index" });
  await api.scanStatus(" queue-1 ");
  await api.exportData({ filter: { range: "7d" }, format: "csv" });
  await api.sessions({ filter: { range: "7d" }, cursor: "a", limit: 10, aggregationVersion: "v2" });
  await api.requests({ filter: { range: "7d" }, cursor: "b", limit: 20, aggregationVersion: "v2", sessionId: "session-1" });
  assert.deepEqual(calls, [
    ["scan", { sourceIDs: ["codex"], mode: "rebuild_index" }],
    ["scan-status", "queue-1"],
    ["export", { filter: { range: "7d" }, format: "csv" }],
    ["sessions", { filter: { range: "7d" }, cursor: "a", limit: 10, aggregationVersion: "v2" }],
    ["requests", { filter: { range: "7d" }, cursor: "b", limit: 20, aggregationVersion: "v2", sessionId: "session-1" }],
  ]);
  assert.throws(() => api.scan(["codex"]), /scan request|sourceIDs/);
  assert.throws(() => api.scanStatus("  "), /queue token/);
  assert.throws(() => api.exportData({ range: "7d" }), /filter/);
  assert.throws(() => api.sessions({ range: "7d" }), /filter/);
  assert.throws(() => api.requests({ filter: {}, aggregationVersion: 2 }), /aggregationVersion/);
  assert.throws(() => api.requests({ filter: {}, sessionId: 7 }), /sessionId/);
});

test("saveExport 只把导出文件标识传给 Go,路径由 Go 侧保存框决定", async () => {
  const calls = [];
  const api = createUsageApi({ SaveUsageExport: async (...args) => { calls.push(args); return "/picked/by/dialog.csv"; } });
  const id = `sha256:${"b".repeat(64)}`;
  assert.equal(await api.saveExport(id), "/picked/by/dialog.csv");
  assert.deepEqual(calls, [[id]]);
  assert.throws(() => api.saveExport(""), /artifact id/);
  assert.throws(() => api.saveExport({ id }), /artifact id/);
});

test("artifact 使用 typed query 并补齐 256KiB 首页默认值", async () => {
  const calls = [];
  const api = createUsageApi({ GetUsageArtifact: async (query) => calls.push(query) });
  await api.artifact({ id: "artifact-1" });
  await api.artifact({ id: "artifact-1", offset: 4, limit: 8 });
  assert.deepEqual(calls, [
    { id: "artifact-1", offset: 0, limit: 262144 },
    { id: "artifact-1", offset: 4, limit: 8 },
  ]);
  assert.throws(() => api.artifact("artifact-1"), /artifact query/);
  assert.throws(() => api.artifact({ id: "" }), /id/);
  assert.throws(() => api.artifact({ id: "artifact-1", offset: -1 }), /offset/);
  assert.throws(() => api.artifact({ id: "artifact-1", limit: 1.5 }), /limit/);
});

test("artifact 保留 Wails CancellablePromise 的 cancel", async () => {
  let cancelled = false;
  const cancellable = Object.assign(Promise.resolve({ content: "" }), { cancel: () => { cancelled = true; } });
  const api = createUsageApi({ GetUsageArtifact: () => cancellable });
  const request = api.artifact({ id: "artifact-1" });
  assert.equal(request, cancellable);
  request.cancel();
  assert.equal(cancelled, true);
  await request;
});

test("artifact 不记录 payload，缺失方法仅报告方法名", async () => {
  const unavailable = createUsageApi({});
  assert.throws(() => unavailable.artifact({ id: "artifact-1" }), /UsageService bindings unavailable/);
  const originalConsole = Object.fromEntries(["log", "error", "warn", "info", "debug"].map((name) => [name, console[name]]));
  let logged = false;
  for (const name of Object.keys(originalConsole)) console[name] = () => { logged = true; };
  try {
	const api = createUsageApi({ GetUsageArtifact: async () => ({ text: "secret" }) });
    assert.deepEqual(await api.artifact({ id: "artifact-1" }), { text: "secret" });
  } finally {
    Object.assign(console, originalConsole);
  }
  assert.equal(logged, false);
});
