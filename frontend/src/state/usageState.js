import { Events } from "@wailsio/runtime";
import { reactive } from "vue";
import { usageApi } from "../services/usageApi.js";
import { defaultUsageQuery, normalizeUsageQuery, toUsageParams } from "./usageQuery.js";
import { transportFilter } from "./usageDashboard.js";

const PANE_RESOURCES = {
  overview: "dashboard", dashboard: "dashboard", settings: "health", health: "health",
  sessions: "sessions", requests: "requests",
};
// 与 Go 侧采集器 source id 一一对应（vibeone-legacy 见 internal/usage/collector/legacy）。
const SCAN_SOURCES = new Set(["claude", "claude-code", "codex", "relay", "otel", "vibeone-legacy"]);
const LIST_PAGE_LIMIT = 100;
const UPDATE_COLLAPSE_MS = 150;

const defaultEventAdapter = {
  subscribe(afterCursor, handlers) {
    void afterCursor;
    const offUpdated = Events.On("usage:updated", (event) => handlers.usageUpdated(event?.data ?? event));
    const offProgress = Events.On("usage:scan-progress", (event) => handlers.scanProgress(event?.data ?? event));
    return () => { offUpdated(); offProgress(); };
  },
};

function errorMessage(error) {
  return error instanceof Error ? error.message : String(error || "服务错误");
}

function canonicalCursor(value) {
  if (typeof value === "bigint") return value >= 0n ? value.toString() : null;
  if (typeof value === "number") return Number.isSafeInteger(value) && value >= 0 ? String(value) : null;
  if (typeof value !== "string" || !/^(0|[1-9]\d*)$/.test(value)) return null;
  return value;
}

function staleCursor(current, next) {
  return next !== null && current !== null && BigInt(next) <= BigInt(current);
}

function progressRecord(previous, payload, cursor) {
  return {
    sourceID: payload.sourceID,
    phase: typeof payload.phase === "string" ? payload.phase : previous?.phase || "",
    completed: Number.isFinite(payload.completed) ? payload.completed : previous?.completed || 0,
    prepared: Number.isFinite(payload.prepared) ? payload.prepared : 0,
    total: Number.isFinite(payload.total) ? payload.total : previous?.total || 0,
    imported: Number.isFinite(payload.imported) ? payload.imported : previous?.imported || 0,
    pendingWork: typeof payload.pendingWork === "boolean" ? payload.pendingWork : false,
    lastError: typeof payload.lastError === "string" ? payload.lastError : previous?.lastError || "",
    eventCursor: cursor ?? previous?.eventCursor ?? null,
  };
}

function isCurrent(store, context, name, version) {
  return !store.disposed && context.versions[name] === version;
}

function setResourceError(store, context, name, version, error) {
  context.errors[name] = { message: errorMessage(error), version, order: ++context.errorOrder };
  store.error = context.errors[name].message;
}

function clearResourceError(store, context, name, version) {
  if (context.errors[name]?.version <= version) delete context.errors[name];
  const latest = Object.values(context.errors).sort((left, right) => right.order - left.order)[0];
  store.error = latest?.message || "";
}

function pendingLifecycle(value) {
  return value === "enabling" || value === "disabling";
}

function syncHealthLifecycle(store, context, result, versions) {
  for (const [kind, key] of [["agent", "agentLifecycle"], ["otel", "otelLifecycle"]]) {
    const running = result?.[kind]?.running;
    if (typeof running === "boolean" && context.versions[kind] === versions[kind] && !versions[`${kind}Pending`] && !pendingLifecycle(store[key])) {
      store[key] = running ? "enabled" : "disabled";
    }
  }
  const ipcConnected = result?.agent?.ipcConnected;
  if (ipcConnected === true) store.eventConnection = "live";
  if (ipcConnected === false) store.eventConnection = "disconnected";
}

function begin(store, context) {
  context.pending += 1;
  store.loading = true;
}

function finish(store, context) {
  context.pending -= 1;
  store.loading = context.pending > 0;
}

function wireQuery(name, query, clock) {
  const filter = transportFilter(toUsageParams(query, clock()));
  return name === "dashboard" ? filter : { filter, cursor: "", limit: LIST_PAGE_LIMIT };
}

async function loadResource(store, api, context, name, clock) {
  const version = ++context.versions[name];
  const lifecycleVersions = {
    agent: context.versions.agent, otel: context.versions.otel,
    agentPending: pendingLifecycle(store.agentLifecycle), otelPending: pendingLifecycle(store.otelLifecycle),
  };
  begin(store, context);
  try {
    const query = name === "health" ? [] : [wireQuery(name, store.query, clock)];
    const result = await api[name](...query);
    if (isCurrent(store, context, name, version)) {
      store[name] = result;
      clearResourceError(store, context, name, version);
      if (name === "health") syncHealthLifecycle(store, context, result, lifecycleVersions);
    }
    return result;
  } catch (error) {
    if (isCurrent(store, context, name, version)) setResourceError(store, context, name, version, error);
    return null;
  } finally {
    finish(store, context);
  }
}

function loadActions(store, api, context, clock) {
  const actions = {
    loadDashboard: () => loadResource(store, api, context, "dashboard", clock),
    loadHealth: () => loadResource(store, api, context, "health", clock),
    loadSessions: () => loadResource(store, api, context, "sessions", clock),
    loadRequests: () => loadResource(store, api, context, "requests", clock),
  };
  return {
    ...actions,
    refreshActivePane: () => actions[`load${PANE_RESOURCES[store.activePane]?.[0]?.toUpperCase() || ""}${PANE_RESOURCES[store.activePane]?.slice(1) || ""}`]?.() || Promise.resolve(null),
  };
}

function timeoutTimers(timers) {
  const fallback = globalThis;
  return {
    setTimeout: typeof timers?.setTimeout === "function" ? timers.setTimeout.bind(timers) : fallback.setTimeout.bind(fallback),
    clearTimeout: typeof timers?.clearTimeout === "function" ? timers.clearTimeout.bind(timers) : fallback.clearTimeout.bind(fallback),
  };
}

function cancelPendingRefresh(context) {
  if (context.updateTimer === null) return;
  context.timers.clearTimeout(context.updateTimer);
  context.updateTimer = null;
}

function scheduleActivePaneRefresh(store, context, actions) {
  if (context.updateTimer !== null) return;
  context.updateTimer = context.timers.setTimeout(async () => {
    context.updateTimer = null;
    if (!store.disposed) await actions.refreshActivePane();
  }, UPDATE_COLLAPSE_MS);
}

function stopSubscription(store, context) {
  context.eventGeneration += 1;
  context.unsubscribe?.();
  context.unsubscribe = null;
  if (!store.disposed) store.eventConnection = "disconnected";
}

function activeEvent(store, context, generation) {
  return !store.disposed && context.eventGeneration === generation;
}

function eventHandlers(store, context, actions, generation) {
  function receive(action, payload) {
    if (!activeEvent(store, context, generation) || canonicalCursor(payload?.eventCursor) === null) return null;
    store.eventConnection = "live";
    clearResourceError(store, context, "events", generation);
    return action(payload);
  }
  return {
    usageUpdated: (payload) => receive(actions.applyUsageUpdated, payload),
    scanProgress: (payload) => receive(actions.applyScanProgress, payload),
    disconnected: () => { if (activeEvent(store, context, generation)) store.eventConnection = "disconnected"; },
  };
}

async function startSubscription(store, context, adapter, actions) {
  if (!adapter || store.disposed) return false;
  stopSubscription(store, context);
  const generation = ++context.eventGeneration;
  store.eventConnection = "connecting";
  try {
    const unsubscribe = await adapter.subscribe(store.eventCursor, eventHandlers(store, context, actions, generation));
    if (!activeEvent(store, context, generation)) { unsubscribe?.(); return false; }
    context.unsubscribe = typeof unsubscribe === "function" ? unsubscribe : null;
    clearResourceError(store, context, "events", generation);
    return true;
  } catch (error) {
    if (activeEvent(store, context, generation)) {
      store.eventConnection = "disconnected";
      setResourceError(store, context, "events", generation, error);
    }
    return false;
  }
}

function eventActions(store, context, adapter, actions) {
  return {
    applyUsageUpdated: (payload = {}) => {
      const resource = PANE_RESOURCES[store.activePane];
      const cursor = canonicalCursor(payload.eventCursor);
      if (cursor === null || !resource || staleCursor(store.eventCursor, cursor)) return Promise.resolve(null);
      if (cursor !== null) store.eventCursor = cursor;
      scheduleActivePaneRefresh(store, context, actions);
      return Promise.resolve(null);
    },
    applyScanProgress: (payload = {}) => {
      const sourceID = typeof payload.sourceID === "string" ? payload.sourceID.trim() : "";
      const cursor = canonicalCursor(payload.eventCursor);
      if (cursor === null || !SCAN_SOURCES.has(sourceID) || staleCursor(store.eventCursor, cursor)) return;
      store.scanProgress[sourceID] = progressRecord(store.scanProgress[sourceID], payload, cursor);
      if (cursor !== null) store.eventCursor = cursor;
    },
    startEventSubscription: () => startSubscription(store, context, adapter, actions),
    reconnectEvents: () => startSubscription(store, context, adapter, actions),
    stopEventSubscription: () => stopSubscription(store, context),
  };
}

function lifecycleActions(store, api, context) {
  async function setLifecycle(method, key, versionKey, enabled) {
    const version = ++context.versions[versionKey];
    store[key] = enabled ? "enabling" : "disabling";
    try {
      const result = await api[method](enabled);
      if (isCurrent(store, context, versionKey, version)) {
        const actual = result && typeof result === "object" && "enabled" in result ? Boolean(result.enabled) : enabled;
        store[key] = actual ? "enabled" : "disabled";
        clearResourceError(store, context, versionKey, version);
      }
      return result;
    } catch (error) {
      if (isCurrent(store, context, versionKey, version)) {
        store[key] = "error";
        setResourceError(store, context, versionKey, version, error);
      }
      return null;
    }
  }
  return {
    setAgentEnabled: (enabled) => setLifecycle("setAgentEnabled", "agentLifecycle", "agent", enabled),
    setOTelEnabled: (enabled) => setLifecycle("setOTelEnabled", "otelLifecycle", "otel", enabled),
  };
}

function initialState(clock) {
  return {
    query: defaultUsageQuery(clock()), activePane: "overview", dashboard: null, health: null,
    sessions: null, requests: null, scanProgress: Object.create(null), loading: false, error: "",
    eventConnection: "disconnected", eventCursor: null, agentLifecycle: "unknown", otelLifecycle: "unknown", disposed: false,
  };
}

export function createUsageStore(api = usageApi, eventAdapter = defaultEventAdapter, clock = () => new Date(), timers = globalThis.window ?? globalThis) {
  const store = reactive(initialState(clock));
  const context = { pending: 0, unsubscribe: null, eventGeneration: 0, updateTimer: null, timers: timeoutTimers(timers), errorOrder: 0, errors: {}, versions: {
    dashboard: 0, health: 0, sessions: 0, requests: 0, agent: 0, otel: 0,
  } };
  const actions = loadActions(store, api, context, clock);
  Object.assign(actions, eventActions(store, context, eventAdapter, actions), lifecycleActions(store, api, context));
  Object.assign(actions, {
    setQuery(query) {
      store.query = normalizeUsageQuery(query);
      for (const name of ["dashboard", "sessions", "requests"]) context.versions[name] += 1;
    },
    // 之前的失败一并忘掉:只清 store.error 的话,下一个无关请求成功时又会把它翻出来。
    retry() { context.errors = {}; store.error = ""; return actions.refreshActivePane(); },
    dispose() { store.disposed = true; cancelPendingRefresh(context); stopSubscription(store, context); store.eventConnection = "disposed"; },
  });
  return Object.assign(store, actions);
}
