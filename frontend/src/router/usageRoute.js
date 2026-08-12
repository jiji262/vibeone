import { computed } from "vue";

const USAGE_PATH = /^\/usage(?:\/|$)/;

export function isUsageRoute(route) {
  const path = typeof route === "string" ? route : route?.path;
  return typeof path === "string" && USAGE_PATH.test(path);
}

function usageFreshness(health) {
  const timestamps = [health?.generatedAt, health?.agent?.lastSuccessAt, ...(health?.sources || []).map((source) => source?.lastSuccessAt)];
  const latest = timestamps.map((value) => new Date(value).getTime())
    .filter((value) => Number.isFinite(value) && value > 0)
    .reduce((newest, value) => Math.max(newest, value), 0);
  if (!latest) return "用量待同步";
  const minutes = Math.max(0, Math.floor((Date.now() - latest) / 60000));
  return minutes < 1 ? "用量刚更新" : minutes < 60 ? `用量 ${minutes}m前` : `用量 ${Math.floor(minutes / 60)}h前`;
}

export function createUsageRouteState(store) {
  return {
    agentText: computed(() => {
      if (store.agentLifecycle === "enabling") return "采集启用中";
      if (store.agentLifecycle === "disabling") return "采集停用中";
      return store.health?.agent?.running || store.agentLifecycle === "enabled" ? "采集 ON" : "采集 OFF";
    }),
    eventText: computed(() => store.eventConnection === "live" ? "事件 LIVE" : store.eventConnection === "connecting" ? "事件连接中" : "事件已断开"),
    freshnessText: computed(() => usageFreshness(store.health)),
    gapText: computed(() => `缺口 ${store.health?.gaps?.length || 0}`),
    canReconnect: computed(() => store.eventConnection === "disconnected"),
  };
}

async function pollUsageHealth(store) {
  const wasDisconnected = store.eventConnection === "disconnected";
  await store.loadHealth();
  if (wasDisconnected && store.eventConnection === "live") await store.refreshActivePane();
}

export function startUsageRouteState(store, intervalMs) {
  let polling = false;
  async function poll() {
    if (polling) return;
    polling = true;
    try { await pollUsageHealth(store); } finally { polling = false; }
  }
  void store.loadHealth();
  void store.startEventSubscription();
  const timer = window.setInterval(() => { void poll(); }, intervalMs);
  return () => { window.clearInterval(timer); store.dispose(); };
}

export async function refreshUsageRouteConnection(store) {
  const wasDisconnected = store.eventConnection === "disconnected";
  await store.startEventSubscription();
  await store.loadHealth();
  if (wasDisconnected && store.eventConnection === "live") await store.refreshActivePane();
}
