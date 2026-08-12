import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { isUsageRoute, refreshUsageRouteConnection, startUsageRouteState } from "../src/router/usageRoute.js";

test("所有用量子路由保持用量导航激活，邻近路径不误匹配", () => {
  for (const path of ["/usage", "/usage/settings", "/usage/requests/request-1"]) {
    assert.equal(isUsageRoute({ path }), true);
  }

  assert.equal(isUsageRoute({ path: "/usageful" }), false);
  assert.equal(isUsageRoute({ path: "/model-config" }), false);
  assert.equal(isUsageRoute(), false);
});

async function source(path) {
  return readFile(new URL(path, import.meta.url), "utf8");
}

test("路由和全局状态条保留用量连接与 Relay 状态契约", async () => {
  const [routerSource, layoutSource, routeSource] = await Promise.all([
    source("../src/router/index.js"),
    source("../src/layouts/MainLayout.vue"),
    source("../src/router/usageRoute.js"),
  ]);

  for (const path of ["/usage", "/usage/settings", "/usage/requests/:id"]) {
    assert.match(routerSource, new RegExp(`path: ["']${path.replace(/[/:]/g, "\\$&")}["']`));
  }
  for (const marker of [
    'n: "04", label: "用量"',
    'provide("usageStore", usageStore)',
    "usageRouteState.agentText",
    "usageRouteState.eventText",
    "usageRouteState.freshnessText",
    "usageRouteState.gapText",
    "检查重连",
    "中继",
    "代理",
  ]) {
    assert.ok(layoutSource.includes(marker), `missing layout contract: ${marker}`);
  }
  assert.match(layoutSource, /@click="refreshUsageRouteConnection\(usageStore\)"/);
  assert.match(routeSource, /await store\.startEventSubscription\(\);\s*await store\.loadHealth\(\);/);
  assert.match(layoutSource, /const usageHealthPollIntervalMs = 5000;/);
});

test("IPC 重连确认后精确补偿一次当前查询", async () => {
  globalThis.window ??= { location: { origin: "http://localhost" }, addEventListener() {}, removeEventListener() {} };
  window._wails ??= {};
  window.wails ??= { invoke() {} };
  window.setInterval ??= () => 0;
  window.clearInterval ??= () => {};
  globalThis.MouseEvent ??= class { constructor() { this.buttons = 0; } };
  globalThis.document ??= { addEventListener() {}, createElement() { return {}; }, head: { appendChild() {} }, documentElement: { addEventListener() {} } };
  globalThis.fetch ??= async () => ({ ok: false });
  const { createUsageStore } = await import("../src/state/usageState.js");
  let dashboardCalls = 0;
  const store = createUsageStore({
    health: async () => ({ agent: { ipcConnected: true, running: true }, sources: [], gaps: [] }),
    dashboard: async () => { dashboardCalls += 1; return { kpis: [] }; },
  }, { subscribe: async () => () => {} });

  await refreshUsageRouteConnection(store);

  assert.equal(store.eventConnection, "live");
  assert.equal(dashboardCalls, 1);
});


test("5 秒 health poll 仅在首次 disconnected 到 connected 时完整刷新当前 pane", async () => {
  let interval;
  let cleared = 0;
  const originalSetInterval = window.setInterval;
  const originalClearInterval = window.clearInterval;
  window.setInterval = (callback, intervalMs) => { interval = { callback, intervalMs }; return 7; };
  window.clearInterval = (id) => { if (id === 7) cleared += 1; };
  let healthCalls = 0;
  let paneRefreshes = 0;
  let disposed = 0;
  const store = {
    eventConnection: "disconnected",
    async loadHealth() {
      healthCalls += 1;
      if (healthCalls >= 2) this.eventConnection = "live";
    },
    async startEventSubscription() {},
    async refreshActivePane() { paneRefreshes += 1; },
    dispose() { disposed += 1; },
  };

  try {
    const stop = startUsageRouteState(store, 5000);
    assert.equal(interval.intervalMs, 5000);
    await interval.callback();
    await interval.callback();
    assert.equal(paneRefreshes, 1);
    stop();
    assert.equal(cleared, 1);
    assert.equal(disposed, 1);
  } finally {
    window.setInterval = originalSetInterval;
    window.clearInterval = originalClearInterval;
  }
});
