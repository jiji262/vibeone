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

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

test("失败保留已有数据并可重试，agent 与 OTel 生命周期单独更新", async () => {
  let attempts = 0;
  const store = createUsageStore({
    dashboard: async () => {
      attempts += 1;
      if (attempts === 1) throw new Error("offline");
      return { kpis: ["fresh"] };
    },
    setAgentEnabled: async (enabled) => enabled,
    setOTelEnabled: async () => { throw new Error("otel offline"); },
  });
  store.dashboard = { kpis: ["old"] };

  await store.loadDashboard();
  assert.deepEqual(store.dashboard, { kpis: ["old"] });
  assert.equal(store.error, "offline");
  await store.retry();
  await store.setAgentEnabled(true);
  await store.setOTelEnabled(true);

  assert.deepEqual(store.dashboard, { kpis: ["fresh"] });
  assert.equal(store.agentLifecycle, "enabled");
  assert.equal(store.otelLifecycle, "error");
});

test("慢的 agent toggle 不覆盖较新的 disabled 意图", async () => {
  const enabled = deferred();
  const store = createUsageStore({
    setAgentEnabled: (value) => value ? enabled.promise : Promise.resolve(false),
  });
  const slow = store.setAgentEnabled(true);
  await store.setAgentEnabled(false);
  enabled.resolve(true);
  await slow;

  assert.equal(store.agentLifecycle, "disabled");
});

test("旧 health 不覆盖更新中的 agent 或 OTel toggle 意图", async () => {
  const health = deferred();
  const agent = deferred();
  const otel = deferred();
  const store = createUsageStore({
    health: () => health.promise,
    setAgentEnabled: () => agent.promise,
    setOTelEnabled: () => otel.promise,
  });

  const loadingHealth = store.loadHealth();
  const enablingAgent = store.setAgentEnabled(true);
  const enablingOTel = store.setOTelEnabled(true);
  health.resolve({ agent: { running: false }, otel: { running: false } });
  await loadingHealth;
  assert.equal(store.agentLifecycle, "enabling");
  assert.equal(store.otelLifecycle, "enabling");
  agent.resolve(true); otel.resolve(true);
  await Promise.all([enablingAgent, enablingOTel]);
  assert.equal(store.agentLifecycle, "enabled");
  assert.equal(store.otelLifecycle, "enabled");
});

test("事件订阅在 heartbeat 前保持 connecting，health IPC 决定 live 或 disconnected", async () => {
  const subscriptions = [];
  let health = { agent: {} };
  const adapter = { subscribe(cursor, handlers) { subscriptions.push({ cursor, handlers }); return () => {}; } };
  const store = createUsageStore({ health: async () => health }, adapter);

  await store.startEventSubscription();
  assert.equal(store.eventConnection, "connecting");
  await store.loadHealth();
  assert.equal(store.eventConnection, "connecting");
  subscriptions[0].handlers.scanProgress({ sourceID: "codex", completed: 1, total: 1, eventCursor: "1" });
  assert.equal(store.eventConnection, "live");
  health = { agent: { ipcConnected: false } };
  store.eventConnection = "connecting";
  await store.loadHealth();
  assert.equal(store.eventConnection, "disconnected");
});

test("成功刷新仅清除自身旧 error，保留并发资源的失败", async () => {
  let dashboardAttempt = 0;
  const store = createUsageStore({
    dashboard: async () => (++dashboardAttempt === 1 ? Promise.reject(new Error("dashboard failed")) : { kpis: [] }),
    sessions: async () => { throw new Error("sessions failed"); },
  });
  await store.loadDashboard();
  await store.loadSessions();
  await store.loadDashboard();

  assert.equal(store.error, "sessions failed");
});

test("toggle 进行中启动的 health 也不会在 toggle 完成后回写旧状态", async () => {
  const health = deferred();
  const agent = deferred();
  const store = createUsageStore({ health: () => health.promise, setAgentEnabled: () => agent.promise });

  const enabling = store.setAgentEnabled(true);
  const loading = store.loadHealth();
  agent.resolve(true);
  await enabling;
  health.resolve({ agent: { running: false } });
  await loading;

  assert.equal(store.agentLifecycle, "enabled");
});

test("成功刷新在没有其他资源错误时清空自身 error", async () => {
  let attempt = 0;
  const store = createUsageStore({ dashboard: async () => {
    if (++attempt === 1) throw new Error("dashboard failed");
    return { kpis: [] };
  } });

  await store.loadDashboard();
  await store.loadDashboard();
  assert.equal(store.error, "");
});
