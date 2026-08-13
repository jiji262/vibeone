<script setup>
import { computed, inject, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import UsageBucketDrawer from "@/components/usage/UsageBucketDrawer.vue";
import UsageFilters from "@/components/usage/UsageFilters.vue";
import UsageHeaderActions from "@/components/usage/UsageHeaderActions.vue";
import UsageHeatmap from "@/components/usage/UsageHeatmap.vue";
import UsageKpiGrid from "@/components/usage/UsageKpiGrid.vue";
import UsageProgressStrip from "@/components/usage/UsageProgressStrip.vue";
import UsageRankings from "@/components/usage/UsageRankings.vue";
import UsageRequests from "@/components/usage/UsageRequests.vue";
import UsageSessions from "@/components/usage/UsageSessions.vue";
import UsageTrend from "@/components/usage/UsageTrend.vue";
import { createArtifactLoader } from "@/components/usage/requestArtifacts.js";
import { usageApi } from "@/services/usageApi.js";
import { createUsageStore } from "@/state/usageState.js";
import { bucketGaps, createDashboardRouteSync, createRefreshRevision, dashboardRouteQuery, drawerHealth, exportRequest, matchingPaneResult, scanRequest } from "@/state/usageDashboard.js";

const props = defineProps({
  api: { type: Object, default: null },
  store: { type: Object, default: null },
  storeFactory: { type: Function, default: createUsageStore },
});

const router = useRouter();
const route = useRoute();
const injectedStore = inject("usageStore", null);
const api = props.api || usageApi;
const store = injectedStore || props.store || props.storeFactory(api);
const bucket = ref(null);
const activePane = ref("overview");
const search = ref("");
const selectedSessionID = ref("");
const action = ref("");
const actionError = ref("");
const exportProgress = ref(null);
const exportStatus = ref("");
const exportArtifacts = createArtifactLoader(api.artifact);
const dashboard = computed(() => store.dashboard || {});
const routeSync = createDashboardRouteSync(route.query);
const sessionRevision = createRefreshRevision();
const requestRevision = createRefreshRevision();
const sessionsRefreshRevision = computed(() => sessionRevision(store.sessions));
const requestsRefreshRevision = computed(() => requestRevision(store.requests));
const sessionResultQuery = ref("");
const requestResultQuery = ref("");
const sessionsPaneResult = computed(() => matchingPaneResult(store.sessions, sessionResultQuery.value, queryKey(store.query)));
const requestsPaneResult = computed(() => matchingPaneResult(store.requests, requestResultQuery.value, queryKey(store.query)));
let queuedRequestID = "";

function message(error) {
  return error instanceof Error ? error.message : String(error || "操作失败");
}

async function refreshOverview() {
  await Promise.all([store.loadDashboard(), store.loadHealth()]);
}

function syncRoute() {
  const query = routeSync.update(store.query, activePane.value, search.value);
  if (query) void router.replace({ path: "/usage", query });
}

function queryKey(query) {
  return JSON.stringify(dashboardRouteQuery(query));
}

function recordResultQuery(result, key) {
  key.value = result ? queryKey(store.query) : "";
}

function applyRouteState(state) {
  const queryChanged = queryKey(store.query) !== queryKey(state.query);
  const paneChanged = activePane.value !== state.pane;
  if (queryChanged) store.setQuery(state.query);
  if (paneChanged) activePane.value = state.pane;
  if (search.value !== state.search) search.value = state.search;
  store.activePane = state.pane;
  return queryChanged || paneChanged;
}

async function setQuery(query) {
  if (queryKey(store.query) === queryKey(query)) return;
  store.setQuery(query);
  if (activePane.value === "overview") await refreshOverview();
}

function setPane(next) {
  if (activePane.value === next) return;
  activePane.value = next;
  store.activePane = next;
  if (next === "overview") void refreshOverview();
}

function setSearch(value) {
  const next = typeof value === "string" ? value.trim() : "";
  if (search.value === next) return;
  search.value = next;
}

async function run(actionName, callback) {
  if (action.value) return;
  action.value = actionName;
  actionError.value = "";
  try {
    await callback();
  } catch (error) {
    actionError.value = message(error);
  } finally {
    action.value = "";
  }
}

function scan() {
  return run("scan", async () => {
    await api.scan(scanRequest());
    await refreshOverview();
  });
}

function exportData() {
  return run("export", async () => {
    exportProgress.value = null;
    exportStatus.value = "";
    const result = await api.exportData(exportRequest(store.query));
    const artifact = result?.artifact;
    if (!artifact?.id) throw new Error("导出未返回 artifact");
    const complete = await exportArtifacts.download(artifact.id, { onProgress: (current, total) => { exportProgress.value = { current, total }; } });
    downloadExport(complete, artifact);
    exportStatus.value = `已保存 ${artifact.filename || "导出文件"}（${complete.totalBytes} B）`;
  });
}

function downloadExport(complete, artifact) {
  const file = new Blob(complete.parts, { type: artifact.mediaType || "application/octet-stream" });
  const link = document.createElement("a");
  link.href = URL.createObjectURL(file);
  link.download = artifact.filename || "cursorhub-usage-export";
  document.body.append(link);
  link.click();
  setTimeout(() => { link.remove(); URL.revokeObjectURL(link.href); }, 0);
}

function openSettings() {
  router.push("/usage/settings");
}

function openRequest(id) {
  if (!id) return;
  bucket.value = null;
  router.push(`/usage/requests/${encodeURIComponent(id)}`);
}

function queueRequest(id) {
  if (!id) return;
  queuedRequestID = id;
  Promise.resolve().then(() => {
    if (queuedRequestID !== id) return;
    queuedRequestID = "";
    openRequest(id);
  });
}

function openSession(id) {
  bucket.value = null;
  selectedSessionID.value = id;
  setPane("sessions");
}

function navigate(target) {
  queuedRequestID = "";
  if (target?.name === "usage-session") openSession(target.id);
  if (target?.name === "usage-request-detail") openRequest(target.id);
}

function openBucket(next) {
  const health = drawerHealth(store.health, dashboard.value.health);
  const chartGaps = Array.isArray(next?.gaps) ? next.gaps : [];
  bucket.value = { ...next, gaps: [...chartGaps, ...bucketGaps(next, health, store.query)] };
}

onMounted(() => {
  applyRouteState(routeSync.current());
  if (activePane.value === "overview") void refreshOverview();
});

watch(() => route.query, (next) => {
  const update = routeSync.applyRoute(next);
  if (update.changed && applyRouteState(update.state) && activePane.value === "overview") void refreshOverview();
}, { deep: true });

watch(() => store.sessions, (result) => recordResultQuery(result, sessionResultQuery));
watch(() => store.requests, (result) => recordResultQuery(result, requestResultQuery));
watch([() => store.query, activePane, search], syncRoute, { deep: true, flush: "post" });
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col overflow-hidden bg-surface-base">
    <header class="sticky top-0 z-10 border-b border-edge-strong bg-surface-base px-6 py-5">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <div class="font-num text-[10px] font-bold tracking-[0.18em] text-brand">LOCAL USAGE</div>
          <h1 class="mt-1 text-[22px] font-bold leading-none text-ink">用量总览</h1>
          <p class="mt-2 text-sm text-ink-mute">所有数字来自本机采集与服务端派生聚合；不切换 Relay 状态。</p>
        </div>
        <UsageHeaderActions :busy="action" :error="actionError" @scan="scan" @export="exportData" @settings="openSettings" />
        <p v-if="exportProgress" class="font-num text-[11px] text-ink-mute">导出下载：{{ exportProgress.current }} / {{ exportProgress.total }} B</p>
        <p v-if="exportStatus" class="font-num text-[11px] text-success">{{ exportStatus }}</p>
      </div>
    </header>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <UsageFilters class="sticky top-0 z-10" :model-value="store.query" @update:model-value="setQuery" />
      <main class="space-y-5 px-6 py-5">
        <nav class="inline-flex rounded-full bg-surface-side p-1" aria-label="用量视图">
          <button v-for="pane in ['overview', 'sessions', 'requests']" :key="pane" type="button" class="rounded-full px-4 py-1.5 font-num text-xs font-bold tracking-[0.08em]" :class="activePane === pane ? 'bg-ink text-surface' : 'text-ink-mute hover:bg-surface-hover'" @click="setPane(pane)">
            {{ pane.toUpperCase() }}
          </button>
        </nav>
        <div v-if="store.error" class="rounded-lg border border-danger-edge bg-danger-tint px-3 py-2 text-sm text-danger-soft">{{ store.error }}</div>
        <div v-if="activePane === 'overview'" class="space-y-5">
          <UsageProgressStrip :loading="store.loading" :progress="store.scanProgress" />
          <UsageKpiGrid :kpis="dashboard.kpis || []" :price-coverage="dashboard.priceCoverage" />
          <div class="grid gap-5 xl:grid-cols-2">
            <UsageTrend :buckets="dashboard.dailyBuckets || []" @open-bucket="openBucket" />
            <UsageHeatmap :cells="dashboard.heatmap || []" :buckets="dashboard.thirtyMinuteBuckets || []" @open-bucket="openBucket" />
          </div>
          <UsageRankings :rankings="dashboard.rankings || []" :query="store.query" @open-filter="setQuery" />
        </div>
        <UsageSessions v-else-if="activePane === 'sessions'" :api="api" :query="store.query" :pane-result="sessionsPaneResult" :refresh-revision="sessionsRefreshRevision" :selected-id="selectedSessionID" @open="selectedSessionID = $event" @navigate="navigate" />
        <UsageRequests v-else :api="api" :query="store.query" :pane-result="requestsPaneResult" :refresh-revision="requestsRefreshRevision" :search-text="search" @open="queueRequest" @navigate="navigate" @update:search-text="setSearch" />
      </main>
    </div>

    <UsageBucketDrawer
      :open="Boolean(bucket)"
      :api="api"
      :query="store.query"
      :bucket="bucket"
      @close="bucket = null"
      @open-session="openSession"
      @open-request="openRequest"
    />
  </div>
</template>
