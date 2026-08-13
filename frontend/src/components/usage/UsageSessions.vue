<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { usageApi } from "../../services/usageApi.js";
import { captureLevelLabel } from "../../state/usageFormat.js";
import { transportFilter } from "../../state/usageDashboard.js";
import { toUsageParams } from "../../state/usageQuery.js";
import UsageSessionPanel from "./UsageSessionPanel.vue";
import { createSessionDetailController, paneResultPage, sessionListQuery, sessionRow } from "./usageRows.js";

const props = defineProps({
  query: { type: Object, default: () => ({}) },
  api: { type: Object, default: () => usageApi },
  pageSize: { type: Number, default: 50 },
  paneResult: { type: Object, default: null },
  refreshRevision: { type: [String, Number], default: "" },
  selectedId: { type: String, default: "" },
});
const emit = defineEmits(["open", "navigate"]);

const items = ref([]);
const nextCursor = ref("");
const loading = ref(false);
const error = ref("");
const selected = ref(null);
const selectedLoading = ref(false);
const selectedError = ref("");
let stableFilter = null;
let stableAggregationVersion = "";
let requestVersion = 0;
let requestedSessionID = "";

const detailController = createSessionDetailController(props.api, (patch) => {
  if ("detail" in patch) selected.value = patch.detail;
  if ("loading" in patch) selectedLoading.value = patch.loading;
  if ("error" in patch) selectedError.value = patch.error;
});
const rows = computed(() => items.value.map(sessionRow));
const selectedID = computed(() => selected.value?.summary?.session?.id ?? selected.value?.session?.id ?? selected.value?.id ?? "");

function errorText(value) {
  return value instanceof Error ? value.message : String(value || "加载失败");
}

function applyPaneResult(value) {
  const page = paneResultPage(value);
  if (!page) return false;
  requestVersion += 1;
  items.value = page.items;
  nextCursor.value = page.nextCursor;
  loading.value = false;
  error.value = "";
  return true;
}

async function loadPage(reset = false) {
  const version = ++requestVersion;
  if (reset) {
    stableFilter = transportFilter(toUsageParams(props.query));
    stableAggregationVersion = props.query?.aggregationVersion || "";
    items.value = [];
    nextCursor.value = "";
    resetSessionDetail();
  }
  if (!stableFilter) stableFilter = transportFilter(toUsageParams(props.query));
  loading.value = true;
  error.value = "";
  try {
    const result = await props.api.sessions(sessionListQuery(stableFilter, reset ? "" : nextCursor.value, props.pageSize, stableAggregationVersion));
    if (version !== requestVersion) return;
    const page = Array.isArray(result?.items) ? result.items : [];
    items.value = reset ? page : [...items.value, ...page];
    nextCursor.value = typeof result?.nextCursor === "string" ? result.nextCursor : "";
  } catch (cause) {
    if (version === requestVersion) error.value = errorText(cause);
  } finally {
    if (version === requestVersion) loading.value = false;
  }
}

async function openSession(value) {
  const id = typeof value === "string" ? value : value?.id;
  if (!id || id === requestedSessionID) return;
  requestedSessionID = id;
  emit("open", id);
  await detailController.open(id);
}

function resetSessionDetail() {
  requestedSessionID = "";
  detailController.reset();
}

function closeSession() {
  resetSessionDetail();
}

async function retrySession() {
  const id = requestedSessionID;
  if (!id) return;
  requestedSessionID = "";
  await openSession(id);
}

function navigate(name, id) {
  if (id) emit("navigate", { name, id });
}

function refreshForQuery() {
  stableFilter = null;
  const initialPaneResult = firstQuery && paneResultPage(props.paneResult);
  firstQuery = false;
  if (!initialPaneResult) void loadPage(true);
}

onBeforeUnmount(() => {
  requestVersion += 1;
  detailController.invalidate();
});

let firstQuery = true;
watch(() => props.paneResult, applyPaneResult, { immediate: true });
watch(() => props.refreshRevision, () => applyPaneResult(props.paneResult));
watch(() => props.query, refreshForQuery, { deep: true, immediate: true });
watch(() => props.selectedId, (id) => {
  if (id) void openSession(id);
}, { immediate: true });
</script>

<template>
  <section class="space-y-3" aria-label="Sessions">
    <div class="flex items-end justify-between gap-3 border-b border-edge pb-2">
      <div>
        <p class="font-num text-[10px] font-bold tracking-[0.1em] text-ink-faint">SESSIONS</p>
        <p class="text-sm text-ink-mute">按原生会话身份与父子关系查看。</p>
      </div>
      <button type="button" class="rounded-full border border-edge px-3 py-1 text-xs hover:bg-surface-hover disabled:opacity-50" :disabled="loading" @click="loadPage(true)">刷新</button>
    </div>

    <p v-if="error" class="rounded-lg border border-danger-edge bg-danger-tint p-3 text-sm text-danger">{{ error }}</p>
    <p v-else-if="loading && !rows.length" class="rounded-lg border border-edge bg-surface p-3 text-sm text-ink-mute">正在加载 Sessions…</p>
    <p v-else-if="!rows.length" class="rounded-lg border border-dashed border-edge bg-surface p-3 text-sm text-ink-mute">当前筛选没有 Session。</p>

    <div v-else class="overflow-x-auto rounded-lg border border-edge bg-surface shadow-card">
      <div class="min-w-[900px]">
        <div class="grid grid-cols-[1.4fr_1fr_1.4fr_1.1fr_1fr_1fr_1fr] border-b border-edge bg-surface-side px-3 py-2 font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">
          <span>原生身份</span><span>项目 / 模型</span><span>起止</span><span>总计 / 活跃</span><span>Token</span><span>费用</span><span>采集 / 父级</span>
        </div>
        <button
          v-for="row in rows"
          :key="row.id"
          type="button"
          class="grid w-full grid-cols-[1.4fr_1fr_1.4fr_1.1fr_1fr_1fr_1fr] border-b border-edge px-3 py-2 text-left text-xs last:border-b-0 hover:bg-surface-hover"
          :class="row.id === selectedID ? 'bg-brand-tint' : ''"
          @click="openSession(row)"
        >
          <span class="min-w-0"><span class="block truncate font-num text-ink">{{ row.nativeID || row.id }}</span><span class="block truncate font-num text-[10px] text-ink-faint">{{ row.source || "—" }}</span></span>
          <span class="min-w-0"><span class="block truncate">{{ row.project || "—" }}</span><span class="block truncate font-num text-[10px] text-ink-faint">{{ row.models?.join(", ") || "—" }}</span></span>
          <span class="font-num text-[10px] text-ink-mute">{{ row.startedAt ? new Date(row.startedAt).toLocaleString() : "—" }}<br>{{ row.endedAt ? new Date(row.endedAt).toLocaleString() : "—" }}</span>
          <span>{{ row.totalDurationText || "—" }}<br><span class="text-ink-faint">{{ row.activeDurationText || "—" }}</span></span>
          <span class="font-num">{{ row.tokensText || "—" }}</span>
          <span class="font-num">{{ row.costText || "—" }}</span>
          <span>{{ captureLevelLabel(row.captureLevel) }}<br><span class="font-num text-[10px] text-ink-faint">{{ row.parentID || "根会话" }}</span></span>
        </button>
      </div>
    </div>

    <button v-if="nextCursor" type="button" class="rounded-full border border-edge px-4 py-2 text-xs hover:bg-surface-hover disabled:opacity-50" :disabled="loading" @click="loadPage()">
      {{ loading ? "加载中…" : "加载更多" }}
    </button>

    <UsageSessionPanel
      v-if="selected || selectedLoading || selectedError"
      :detail="selected"
      :loading="selectedLoading"
      :error="selectedError"
      @close="closeSession"
      @retry="retrySession"
      @navigate-session="openSession"
      @navigate-request="navigate('usage-request-detail', $event)"
    />
  </section>
</template>
