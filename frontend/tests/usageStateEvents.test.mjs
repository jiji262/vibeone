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
test("事件订阅以最后 cursor 重连，并在 dispose 后取消订阅", async () => {
  const subscriptions = [];
  let cancelled = 0;
  const adapter = {
    subscribe(afterCursor, handlers) {
      subscriptions.push({ afterCursor, handlers });
      return () => { cancelled += 1; };
    },
  };
  const store = createUsageStore({ dashboard: async () => ({ kpis: [] }) }, adapter);
  await store.startEventSubscription();
  subscriptions[0].handlers.scanProgress({ sourceID: "claude", completed: 1, total: 2, eventCursor: 8 });
  subscriptions[0].handlers.disconnected();
  await store.startEventSubscription();
  store.dispose();

  assert.equal(subscriptions[1].afterCursor, "8");
  assert.equal(cancelled, 2);
  assert.equal(store.eventConnection, "disposed");
});

test("Sessions 与 Requests pane 按当前筛选刷新且拒绝迟到列表响应", async () => {
  const first = deferred();
  const second = deferred();
  const calls = [];
  let sessionCall = 0;
  const timers = fakeTimeouts();
  const store = createUsageStore({
    sessions: async (params) => {
      calls.push(params);
      return ++sessionCall === 1 ? first.promise : second.promise;
    },
    requests: async (params) => ({ items: [params.filter.fromUTC] }),
  }, null, () => new Date("2026-08-09T00:00:00Z"), timers);
  store.setQuery(query);
  store.activePane = "sessions";

  await store.applyUsageUpdated({ eventCursor: "1" });
  const older = timers.fireNext();
  await store.applyUsageUpdated({ eventCursor: "2" });
  const newer = timers.fireNext();
  second.resolve({ items: ["new"] });
  await newer;
  first.resolve({ items: ["old"] });
  await older;

  assert.equal("range" in calls[0], false);
  assert.deepEqual(calls[0].filter.tools, ["codex"]);
  assert.equal(calls[0].cursor, "");
  assert.equal(calls[0].limit, 100);
  assert.deepEqual(store.sessions, { items: ["new"] });
  store.activePane = "requests";
  await store.applyUsageUpdated({ eventCursor: "3" });
  await timers.fireNext();
  assert.deepEqual(store.requests, { items: [calls[0].filter.fromUTC] });
});

test("没有可刷新的 pane 时不推进 cursor，数字 cursor 按 BigInt 规范化", async () => {
  const store = createUsageStore({ sessions: async () => ({ items: [] }) });
  store.activePane = "detail";
  await store.applyUsageUpdated({ eventCursor: "9007199254740993" });
  assert.equal(store.eventCursor, null);

  store.activePane = "sessions";
  await store.applyUsageUpdated({ eventCursor: "9007199254740993" });
  await store.applyUsageUpdated({ eventCursor: "9007199254740992" });
  assert.equal(store.eventCursor, "9007199254740993");
  store.applyScanProgress({ sourceID: "codex", completed: 1, total: 1, eventCursor: 7 });
  assert.equal(store.eventCursor, "9007199254740993");
});

test("dispose 使迟到订阅和 handler 失效，并不会把连接改回 live", async () => {
  const pending = deferred();
  let handler;
  let released = 0;
  const store = createUsageStore({ dashboard: async () => ({ kpis: ["fresh"] }) }, {
    subscribe(_cursor, handlers) {
      handler = handlers;
      return pending.promise;
    },
  });

  const starting = store.startEventSubscription();
  store.dispose();
  pending.resolve(() => { released += 1; });
  await starting;
  await handler.usageUpdated({ eventCursor: 1 });

  assert.equal(released, 1);
  assert.equal(store.eventConnection, "disposed");
  assert.equal(store.dashboard, null);
});

test("默认 Wails adapter 解包 event.data 并以 running 映射 agent 生命周期", async () => {
  let dashboardCalls = 0;
  const timers = fakeTimeouts();
  const store = createUsageStore({
    dashboard: async () => ({ kpis: [++dashboardCalls] }),
    health: async () => ({ agent: { running: true } }),
  }, undefined, undefined, timers);

  await store.startEventSubscription();
  window._wails.dispatchWailsEvent({ name: "usage:updated", data: { eventCursor: "4", raw: "secret" } });
  await timers.runAll();
  await store.loadHealth();
  store.dispose();

  assert.equal(dashboardCalls, 1);
  assert.equal(store.eventCursor, "4");
  assert.equal(store.agentLifecycle, "enabled");
  assert.equal(JSON.stringify(store).includes("secret"), false);
});

test("cursor 只接受 canonical decimal、safe integer 或 BigInt", async () => {
  const store = createUsageStore({ sessions: async () => ({ items: [] }) });
  store.activePane = "sessions";
  await store.applyUsageUpdated({ eventCursor: "007" });
  await store.applyUsageUpdated({ eventCursor: Number.MAX_SAFE_INTEGER + 1 });
  assert.equal(store.eventCursor, null);
  await store.applyUsageUpdated({ eventCursor: 7n });
  assert.equal(store.eventCursor, "7");
});

test("scan progress 使用 null-prototype allowlist，拒绝 __proto__ 与未知 source", () => {
  const store = createUsageStore({});
  store.applyScanProgress({ sourceID: "__proto__", completed: 1, total: 1, eventCursor: "1" });
  store.applyScanProgress({ sourceID: "unknown", completed: 1, total: 1, eventCursor: "2" });
  store.applyScanProgress({ sourceID: "codex", completed: 1, total: 1, eventCursor: "3" });

  assert.equal(Object.getPrototypeOf(store.scanProgress), null);
  assert.equal(store.scanProgress.unknown, undefined);
  assert.equal(store.scanProgress.codex.completed, 1);
});

test("legacy 采集器 source id 在 scan source allowlist 内", () => {
  // 从 allowlist 里删掉会让历史归档源的扫描进度事件被静默丢弃。
  const store = createUsageStore({});
  store.applyScanProgress({ sourceID: "vibeone-legacy", completed: 3, total: 9, eventCursor: "1" });
  assert.equal(store.scanProgress["vibeone-legacy"].completed, 3);
});

test("无效 cursor 不刷新、不写入 progress，状态保持不变", async () => {
  let sessions = 0;
  const store = createUsageStore({ sessions: async () => ({ items: [++sessions] }) });
  store.activePane = "sessions";
  store.sessions = { items: ["existing"] };
  store.scanProgress.codex = { sourceID: "codex", completed: 1, total: 1, eventCursor: "1" };
  const before = JSON.stringify({ sessions: store.sessions, progress: store.scanProgress, cursor: store.eventCursor });

  await store.applyUsageUpdated({ eventCursor: "01" });
  store.applyScanProgress({ sourceID: "codex", completed: 2, total: 2, eventCursor: Number.MAX_SAFE_INTEGER + 1 });

  assert.equal(sessions, 0);
  assert.equal(JSON.stringify({ sessions: store.sessions, progress: store.scanProgress, cursor: store.eventCursor }), before);
});

test("成功订阅与首次 heartbeat 清除当前 generation 的 events error", async () => {
  let fail = true;
  let handlers;
  const adapter = {
    subscribe(_cursor, nextHandlers) {
      handlers = nextHandlers;
      if (fail) throw new Error("event offline");
      return () => {};
    },
  };
  const store = createUsageStore({ dashboard: async () => ({ kpis: [] }) }, adapter);

  await store.startEventSubscription();
  assert.equal(store.error, "event offline");
  fail = false;
  await store.startEventSubscription();
  assert.equal(store.error, "");
  handlers.usageUpdated({ eventCursor: "1" });
  assert.equal(store.error, "");
});

function fakeTimeouts() {
  let nextID = 0;
  const pending = new Map();
  return {
    setTimeout(callback) { const id = ++nextID; pending.set(id, callback); return id; },
    clearTimeout(id) { pending.delete(id); },
    count() { return pending.size; },
    fireNext() {
      const [id, callback] = pending.entries().next().value || [];
      if (!callback) return null;
      pending.delete(id);
      return callback();
    },
    async runAll() {
      while (pending.size) await this.fireNext();
    },
  };
}

test("usage updated 在 150ms 内折叠为一次当前 pane 查询，scan progress 不查询且 dispose 清 timer", async () => {
  const timers = fakeTimeouts();
  let dashboardCalls = 0;
  const store = createUsageStore({
    dashboard: async () => ({ kpis: [++dashboardCalls] }),
  }, null, () => new Date("2026-08-09T00:00:00Z"), timers);

  await store.applyUsageUpdated({ eventCursor: "1" });
  await store.applyUsageUpdated({ eventCursor: "2" });
  store.applyScanProgress({ sourceID: "codex", completed: 1, total: 2, eventCursor: "3" });

  assert.equal(dashboardCalls, 0);
  assert.equal(timers.count(), 1);
  await timers.runAll();
  assert.equal(dashboardCalls, 1);

  await store.applyUsageUpdated({ eventCursor: "4" });
  assert.equal(timers.count(), 1);
  store.dispose();
  await timers.runAll();
  assert.equal(dashboardCalls, 1);
});
