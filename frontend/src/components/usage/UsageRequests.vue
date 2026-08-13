<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { usageApi } from "../../services/usageApi.js";
import { captureLevelLabel } from "../../state/usageFormat.js";
import { transportFilter } from "../../state/usageDashboard.js";
import { toUsageParams } from "../../state/usageQuery.js";
import UsageSearchBox from "./UsageSearchBox.vue";
import { createRequestExplorer, createSearchTextSync, paneResultPage, requestNavigation, requestRow } from "./usageRows.js";

const props = defineProps({
  query: { type: Object, default: () => ({}) },
  api: { type: Object, default: () => usageApi },
  pageSize: { type: Number, default: 50 },
  paneResult: { type: Object, default: null },
  refreshRevision: { type: [String, Number], default: "" },
  searchText: { type: String, default: "" },
});
const emit = defineEmits(["open", "navigate", "update:searchText"]);

const items = ref([]);
const nextCursor = ref("");
const loading = ref(false);
const error = ref("");
const text = ref(props.searchText);
const searchPending = ref(false);
let stableFilter = null;
let stableAggregationVersion = "";
let requestVersion = 0;
const searchTextSync = createSearchTextSync();
const explorer = computed(() => createRequestExplorer(props.api));
const isSearch = computed(() => Boolean(text.value.trim()));
const rows = computed(() => items.value.map((item) => {
  const row = requestRow(item);
  const searchResult = typeof item?.entityType === "string" && item.entityType;
  const searchRow = searchResult ? {
    ...row,
    id: item.entityId || row.id,
    searchField: item.field || "",
    snippet: item.snippet || "",
    entityType: item.entityType,
    requestID: item.requestId || item.requestID || "",
  } : row;
  return { ...searchRow, navigation: requestNavigation(searchRow) };
}));

function errorText(value) {
  return value instanceof Error ? value.message : String(value || "加载失败");
}

function applyPaneResult(value) {
  if (text.value.trim()) return false;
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
    nextCursor.value = "";
  }
  if (!stableFilter) stableFilter = transportFilter(toUsageParams(props.query));
  loading.value = true;
  error.value = "";
  try {
    const result = await explorer.value.load(stableFilter, text.value, reset ? "" : nextCursor.value, props.pageSize, stableAggregationVersion);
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

function stageSearch(value) {
  requestVersion += 1;
  text.value = value;
  searchPending.value = true;
  nextCursor.value = "";
}

function search(value) {
  text.value = value;
  searchPending.value = false;
  searchTextSync.local(value);
  emit("update:searchText", value);
  loadPage(true);
}

function retry() {
  loadPage(true);
}

function openRow(row) {
  if (!row.navigation) return;
  emit("open", row.navigation.id);
  emit("navigate", row.navigation);
}

function refreshForQuery() {
  stableFilter = null;
  const initialPaneResult = firstQuery && !text.value.trim() && paneResultPage(props.paneResult);
  firstQuery = false;
  if (!initialPaneResult) loadPage(true);
}

function refreshSearchForRealtime() {
  if (!text.value.trim()) return applyPaneResult(props.paneResult);
  if (!searchPending.value) loadPage(true);
}

onBeforeUnmount(() => {
  requestVersion += 1;
});

let firstQuery = true;
watch(() => props.searchText, (value) => {
  if (!searchTextSync.shouldReload(value, text.value)) return;
  text.value = value;
  searchPending.value = false;
  loadPage(true);
});
watch(() => props.paneResult, applyPaneResult, { immediate: true });
watch(() => props.refreshRevision, refreshSearchForRealtime);
watch(() => props.query, () => {
  refreshForQuery();
}, { deep: true, immediate: true });
</script>

<template>
  <section class="space-y-3" aria-label="Requests">
    <div class="flex flex-wrap items-end justify-between gap-3 border-b border-edge pb-2">
      <div>
        <p class="font-num text-[10px] font-bold tracking-[0.1em] text-ink-faint">REQUESTS</p>
        <p class="text-sm text-ink-mute">每行代表一个逻辑请求；重试与计费 attempt 单独计数。</p>
      </div>
      <div class="w-full max-w-sm"><UsageSearchBox :model-value="text" @update:model-value="stageSearch" @search="search" /></div>
    </div>

    <div v-if="error" class="flex items-center justify-between gap-3 rounded-lg border border-danger-edge bg-danger-tint p-3 text-sm text-danger">
      <span>{{ error }}</span><button type="button" class="rounded-full border border-danger-edge px-3 py-1 text-xs" @click="retry">重试</button>
    </div>
    <p v-if="loading && !rows.length" class="rounded-lg border border-edge bg-surface p-3 text-sm text-ink-mute">正在加载 Requests…</p>
    <p v-else-if="!rows.length" class="rounded-lg border border-dashed border-edge bg-surface p-3 text-sm text-ink-mute">{{ isSearch ? "没有匹配的本地证据。" : "当前筛选没有请求。" }}</p>

    <div v-else class="overflow-x-auto rounded-lg border border-edge bg-surface shadow-card">
      <div class="min-w-[820px]">
        <div v-if="isSearch" class="grid grid-cols-[1fr_1fr_2fr] border-b border-edge bg-surface-side px-3 py-2 font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">
          <span>实体</span><span>命中字段</span><span>证据片段</span>
        </div>
        <div v-else class="grid grid-cols-[1.2fr_.7fr_.8fr_1.4fr_.8fr_.8fr_1fr] border-b border-edge bg-surface-side px-3 py-2 font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">
          <span>逻辑请求</span><span>ATTEMPTS</span><span>状态</span><span>模型 / 延迟</span><span>Token</span><span>费用</span><span>采集</span>
        </div>
        <button
          v-for="row in rows"
          :key="[row.entityType || 'request', row.id, row.searchField || ''].join(':')"
          type="button"
          class="w-full border-b border-edge px-3 py-2 text-left text-xs last:border-b-0 hover:bg-surface-hover"
          :class="isSearch ? 'grid grid-cols-[1fr_1fr_2fr]' : 'grid grid-cols-[1.2fr_.7fr_.8fr_1.4fr_.8fr_.8fr_1fr]'"
          @click="openRow(row)"
        >
          <template v-if="isSearch">
            <span class="font-num">{{ row.entityType || "request" }}:{{ row.id }}</span>
            <span class="font-num text-ink-mute">{{ row.searchField || "—" }}{{ row.navigation ? "" : " · 不可下钻" }}</span>
            <span class="truncate text-ink-mute">{{ row.snippet || "—" }}</span>
          </template>
          <template v-else>
            <span class="font-num">{{ row.id || "—" }}<span class="block text-[10px] text-ink-faint">{{ row.source || "—" }}</span></span>
            <span class="font-num">{{ row.attemptCount }}</span>
            <span>{{ row.status || "—" }}</span>
            <span class="min-w-0"><span class="block truncate">{{ row.model || "—" }}</span><span class="font-num text-[10px] text-ink-faint">{{ row.latencyText || "—" }}</span></span>
            <span class="font-num">{{ row.tokensText || "—" }}</span>
            <span class="font-num">{{ row.costText || "—" }}</span>
            <span>{{ captureLevelLabel(row.captureLevel) }}</span>
          </template>
        </button>
      </div>
    </div>

    <button v-if="nextCursor" type="button" class="rounded-full border border-edge px-4 py-2 text-xs hover:bg-surface-hover disabled:opacity-50" :disabled="loading || searchPending" @click="loadPage()">
      {{ loading ? "加载中…" : "加载更多" }}
    </button>
  </section>
</template>
