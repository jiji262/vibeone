import test from "node:test";
import assert from "node:assert/strict";
globalThis.window ??= { location: { origin: "http://localhost" }, addEventListener() {}, removeEventListener() {} };
window._wails ??= {};
window.wails ??= { invoke() {} };
window.setInterval ??= () => 0;
window.clearInterval ??= () => {};
globalThis.MouseEvent ??= class { constructor() { this.buttons = 0; } };
globalThis.document ??= { addEventListener() {}, createElement() { return {}; }, head: { appendChild() {} }, documentElement: { addEventListener() {} } };
globalThis.fetch ??= async () => ({ ok: false });
const { createUsageStore } = await import("../src/state/usageState.js");

const query = { range: "30d", timezone: "UTC", tools: ["codex"] };

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

function fakeTimeouts() {
  const pending = new Map();
  let nextID = 0;
  return {
    setTimeout(callback) { const id = ++nextID; pending.set(id, callback); return id; },
    clearTimeout(id) { pending.delete(id); },
    async runAll() {
      while (pending.size) {
        const [id, callback] = pending.entries().next().value;
        pending.delete(id);
        await callback();
      }
    },
  };
}

test("Dashboard 使用 canonical query 且筛选在刷新后保持不变", async () => {
  const calls = [];
  const timers = fakeTimeouts();
  const store = createUsageStore({
    dashboard: async (params) => { calls.push(params); return { kpis: [params.fromUTC] }; },
  }, null, () => new Date("2026-08-09T00:00:00Z"), timers);

  store.setQuery(query);
  await store.loadDashboard();
  await store.applyUsageUpdated({ scope: "dashboard", eventCursor: 1 });
  await timers.runAll();

  assert.equal(calls.length, 2);
  assert.equal("range" in calls[0], false);
  assert.equal(calls[0].fromUTC, "2026-07-10T00:00:00.000Z");
  assert.deepEqual(calls[0].tools, ["codex"]);
  assert.deepEqual(store.query, { ...store.query, range: "30d", timezone: "UTC", tools: ["codex"] });
  assert.deepEqual(store.dashboard, { kpis: ["2026-07-10T00:00:00.000Z"] });
});

test("同一 pane 的迟到响应不会覆盖最新 Dashboard", async () => {
  const first = deferred();
  const second = deferred();
  let call = 0;
  const store = createUsageStore({
    dashboard: async () => (++call === 1 ? first.promise : second.promise),
  });

  const initial = store.loadDashboard();
  const latest = store.loadDashboard();
  second.resolve({ kpis: ["new"] });
  await latest;
  first.resolve({ kpis: ["old"] });
  await initial;

  assert.deepEqual(store.dashboard, { kpis: ["new"] });
});

test("usage updated 只刷新当前打开的 pane，且不清空现有数据", async () => {
  let dashboardCalls = 0;
  let healthCalls = 0;
  const timers = fakeTimeouts();
  const store = createUsageStore({
    dashboard: async () => ({ kpis: [++dashboardCalls] }),
    health: async () => ({ sources: [++healthCalls] }),
  }, null, undefined, timers);
  store.dashboard = { kpis: ["existing"] };
  store.activePane = "requests";

  await store.applyUsageUpdated({ eventCursor: 2 });
  await timers.runAll();
  assert.equal(dashboardCalls, 0);
  assert.equal(healthCalls, 0);
  assert.deepEqual(store.dashboard, { kpis: ["existing"] });

  store.activePane = "overview";
  await store.applyUsageUpdated({ eventCursor: 3 });
  await timers.runAll();
  assert.equal(dashboardCalls, 1);
  assert.equal(healthCalls, 0);
});

test("scan progress 按 source 合并并对重放 cursor 幂等", () => {
  const store = createUsageStore({});
  store.applyScanProgress({ sourceID: "codex", phase: "backfill", completed: 9, total: 10, eventCursor: "7", raw: "secret" });
  store.applyScanProgress({ sourceID: "codex", completed: 10, eventCursor: "7", raw: "replayed" });

  assert.deepEqual(store.scanProgress.codex, {
    sourceID: "codex", phase: "backfill", completed: 9, prepared: 0, total: 10, imported: 0, pendingWork: false, lastError: "", eventCursor: "7",
  });
  assert.equal(JSON.stringify(store).includes("secret"), false);
});

test("较旧的 scan cursor 不覆盖较新的 source 进度", () => {
  const store = createUsageStore({});
  store.applyScanProgress({ sourceID: "codex", completed: 10, total: 10, eventCursor: 10 });
  store.applyScanProgress({ sourceID: "codex", completed: 2, total: 10, eventCursor: 9 });

  assert.equal(store.scanProgress.codex.completed, 10);
});
