<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ownKeyArt from "@/assets/illustrations/own-key.png";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import FilterMenu from "@/components/usage/FilterMenu.vue";
import DonutCard from "@/components/usage/local/DonutCard.vue";
import HeatmapCard from "@/components/usage/local/HeatmapCard.vue";
import RangePills from "@/components/usage/local/RangePills.vue";
import ScanBanner from "@/components/usage/local/ScanBanner.vue";
import RecordsTable from "@/components/usage/local/RecordsTable.vue";
import TrendCard from "@/components/usage/local/TrendCard.vue";
import UsageExportButton from "@/components/usage/local/UsageExportButton.vue";
import { usageApi } from "@/services/usageApi.js";
import { kpiCostState, scanCompletionMessage } from "@/state/usageCostView.js";
import { scanRequest, transportFilter } from "@/state/usageDashboard.js";
import { LOCAL_DIMENSIONS, localKpiRows } from "@/state/usageLocalModel.js";
import {
  createManualScanController,
  createScanTracker,
  mergeScanSources,
  scanButtonText,
  scanSkeletonActive,
  scanStateActive,
  visibleScanRows,
} from "@/state/usageScanModel.js";
import { toUsageParams } from "@/state/usageQuery.js";
import { createUsageStore } from "@/state/usageState.js";

// 本机用量页:布局对齐 vibecafe.ai/usage(KPI 两排→趋势/热力→四张分布→详细记录),
// 皮肤完全走 Atrium token。数据来自本地采集(claude-code/codex 历史 + Relay 捕获)。
const store = createUsageStore(usageApi);
const dashboard = computed(() => store.dashboard || {});
const kpiRows = computed(() => localKpiRows(dashboard.value.kpis, {
  knownCostMicroUsd: dashboard.value.knownCostMicroUsd,
  priceCoverage: dashboard.value.priceCoverage,
}));
// 完成横幅按费用卡片的状态码选文案:含社区价近似时不能再说「已是精确值」。
const scanCompletionText = computed(() => scanCompletionMessage(kpiCostState(kpiRows.value)));
const timezone = computed(() => store.query.timezone);
const scanBusy = ref(false);
const scanError = ref("");
const scanPaused = ref(false);
const scanStatus = ref("");
const scanActive = computed(() => scanStateActive(scanStatus.value));
const scanLabel = computed(() => scanButtonText(scanStatus.value));

// 详细记录与 dashboard 用同一份清洗后的 filter:后端是 DisallowUnknownFields 的
// 严格解码,transportFilter 只保留 DashboardFilter 认识的字段——直接把 range/
// pricingMode 等前端态传过去会整个请求被拒。深拷贝防止子组件 watch 引用比较失真。
const recordsFilter = computed(() => JSON.parse(JSON.stringify(transportFilter(toUsageParams(store.query)))));

const scanTracker = createScanTracker();
const scanRows = ref([]);
// 事件流 + Health 快照双源:打开页面时快照先把横幅立起来,事件流随后接管。
watch(() => JSON.stringify([store.scanProgress, store.health?.scanProgress]), () => {
  scanRows.value = scanTracker.update(mergeScanSources(store.scanProgress, store.health?.scanProgress));
}, { immediate: true });

// 总览/明细双视图,经路由 query 同步,右上角切换。
const VIEW_OPTIONS = [
  { label: "总览", value: "overview", icon: "icon-[mdi--view-dashboard-outline]" },
  { label: "明细", value: "records", icon: "icon-[mdi--file-document-outline]" },
];
const route = useRoute();
const router = useRouter();
const view = ref(route.query.view === "records" ? "records" : "overview");
// 路由复用同一组件,query 变化不重跑 setup;外部导航(深链/前进后退)靠 watch 同步。
watch(() => route.query.view, (value) => {
  view.value = value === "records" ? "records" : "overview";
});
function setView(next) {
  if (view.value === next) return;
  view.value = next;
  void router.replace({ query: { ...route.query, view: next === "records" ? "records" : undefined } });
}
const showSkeleton = computed(() => scanSkeletonActive(scanRows.value, kpiRows.value));
// 自动增量扫描在纯跳过时保持静默；用户主动点击后始终显示，避免“按钮没反应”。
const bannerRows = computed(() => visibleScanRows(scanRows.value, showSkeleton.value, scanActive.value));
// 快速统计出数后,扫描横幅降调为「后台补全」——数字已在,进度只关乎精确化。
const scanRefining = computed(() => bannerRows.value.length > 0 && !showSkeleton.value);
// 空态:没有扫描在跑、所选范围内也没有任何用量时,用插画代替一屏零值。
const usageEmpty = computed(() => Boolean(store.dashboard) && !store.error && !scanBusy.value && !scanActive.value
  && bannerRows.value.length === 0 && !(dashboard.value.kpis || []).some((kpi) => Number(kpi?.value) > 0));
// 扫描收尾提示:横幅从「有进度」变为「无进度」时亮一条完成横幅,10s 自淡出。
// 盯的是可见行:横幅根本没出现过的静默扫描,不值得一条"完成"提示。
const scanFinished = ref(false);
let finishedTimer = null;
function showScanFinished() {
  scanFinished.value = true;
  if (finishedTimer) window.clearTimeout(finishedTimer);
  finishedTimer = window.setTimeout(() => { scanFinished.value = false; }, 10_000);
}
watch(bannerRows, (entries, previous) => {
  if ((previous?.length || 0) > 0 && entries.length === 0 && !scanPaused.value && !scanActive.value && !scanError.value) {
    showScanFinished();
  }
});

function setRange(range) {
  store.setQuery({ ...store.query, range });
  void store.loadDashboard();
}

// 自定义范围:面板「应用」后带上起止 UTC 界;normalize 校验不过会静默回落 7d。
function setCustomRange(bounds) {
  store.setQuery({ ...store.query, range: "custom", ...bounds });
  void store.loadDashboard();
}

function setDimension(key, values) {
  store.setQuery({ ...store.query, [key]: values });
  void store.loadDashboard();
}

// 维度筛选的候选项来自当前 rankings:本地数据里出现过什么就能筛什么。
function optionsFor(dimension) {
  return (dashboard.value.rankings || [])
    .filter((ranking) => ranking.dimension === dimension)
    .map((ranking) => ranking.key);
}

function applyManualScanState(state) {
  scanBusy.value = state.busy;
  scanPaused.value = state.paused;
  scanStatus.value = state.status;
  scanError.value = state.error;
  if (state.status === "submitting") scanFinished.value = false;
}

const manualScan = createManualScanController({
  api: usageApi,
  request: scanRequest,
  timers: window,
  onChange: applyManualScanState,
  onSettled({ failed }) {
    void store.loadDashboard();
    void store.loadHealth();
    if (!failed) showScanFinished();
  },
});

function scanNow() {
  return manualScan.start();
}

function pauseScan() {
  return manualScan.pause();
}

let refreshTimer = null;
watch(scanRows, (entries) => {
  // 扫描进行中每 5s 刷一次总览;结束后停止。事件流本身会推进 scanProgress。
  if (entries.length > 0 && !refreshTimer) {
    refreshTimer = setInterval(() => { void store.loadDashboard(); void store.loadHealth(); }, 5000);
  } else if (entries.length === 0 && refreshTimer) {
    clearInterval(refreshTimer);
    refreshTimer = null;
    void store.loadDashboard();
  }
});

onMounted(() => {
  void store.loadDashboard();
  void store.loadHealth();
  void store.reconnectEvents?.();
});
onBeforeUnmount(() => {
  manualScan.dispose();
  if (refreshTimer) clearInterval(refreshTimer);
  if (finishedTimer) window.clearTimeout(finishedTimer);
  store.dispose();
});
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto px-6 pb-8 xl:px-10 [&>*]:shrink-0">
    <!-- 页头与其他页同规格(pt-[26px]、下距 20px):外层 gap-3.5 已占 14px,这里只补 pb-1.5 -->
    <header class="flex flex-wrap items-center gap-x-5 gap-y-3 pb-1.5 pt-[26px]">
      <div class="min-w-0">
        <h1 class="text-[26px] font-semibold tracking-[-0.02em]">用量</h1>
        <p class="mt-[5px] text-[14px] text-ink-2">
          <span>Claude Code、Codex 的本机历史</span> ·
          <button
            type="button"
            class="text-accent-ink transition-colors hover:brightness-110"
            @click="router.push('/clients/cursor/usage')"
          >Cursor 用量 →</button>
        </p>
      </div>
      <div class="ml-auto flex items-center gap-2.5">
        <SegmentedControl :model-value="view" :options="VIEW_OPTIONS" aria-label="用量视图" @update:model-value="setView" />
        <UsageExportButton :query="store.query" />
        <button
          type="button"
          class="center-row h-[36px] gap-1.5 rounded bg-accent px-4 text-[13.5px] font-medium text-accent-on transition-opacity disabled:opacity-60"
          :disabled="scanBusy || scanActive"
          @click="scanNow"
        >
          <span class="icon-[mdi--refresh] text-[16px]" :class="{ 'animate-spin': scanBusy || scanActive }"></span>
          {{ scanLabel }}
        </button>
      </div>
    </header>

    <div class="flex flex-wrap items-center gap-2.5">
      <RangePills
        :model-value="store.query.range"
        :fromUTC="store.query.fromUTC || ''"
        :toUTC="store.query.toUTC || ''"
        @update:model-value="setRange"
        @apply-custom="setCustomRange"
      />
      <div class="ml-auto flex flex-wrap items-center gap-2.5">
        <FilterMenu label="工具" :options="optionsFor('tool')" :model-value="store.query.tools" @update:model-value="setDimension('tools', $event)" />
        <FilterMenu label="模型" :options="optionsFor('model')" :model-value="store.query.models" @update:model-value="setDimension('models', $event)" />
        <FilterMenu label="项目" :options="optionsFor('project')" :model-value="store.query.projects" @update:model-value="setDimension('projects', $event)" />
        <FilterMenu label="终端" :options="optionsFor('terminal')" :model-value="store.query.terminals" @update:model-value="setDimension('terminals', $event)" />
      </div>
    </div>

    <div v-if="scanError || store.error" class="rounded-xl bg-danger-tint px-3.5 py-2.5 text-[13px] text-danger-deepink">
      {{ scanError || store.error }}
    </div>

    <ScanBanner :rows="scanPaused ? [] : bannerRows" :paused="scanPaused" :busy="scanBusy" :refining="scanRefining" :status="scanStatus" @pause="pauseScan" @resume="scanNow" />

    <div v-if="scanFinished" class="flex items-center gap-2.5 rounded-3xl bg-accent-tint px-[26px] py-3.5">
      <span class="icon-[mdi--check] text-[17px] text-accent-ink"></span>
      <span class="text-[13.5px] font-medium text-accent-ink">本机历史扫描完成</span>
      <span class="text-[12.5px] text-accent-ink">{{ scanCompletionText }}</span>
      <button type="button" class="center-row ml-auto size-6 rounded-full text-accent-ink hover:bg-card" @click="scanFinished = false">
        <span class="icon-[ic--round-close] text-[15px]"></span>
      </button>
    </div>

    <div v-if="view === 'overview' && usageEmpty" class="border border-dashed border-dash bg-well px-8 py-12 text-center">
      <img :src="ownKeyArt" alt="一把钥匙连着一只计量表的示意图" class="atr-art mx-auto w-[320px]" />
      <div class="mt-5 text-[18px] font-semibold tracking-[-0.01em]">这段时间还没有用量</div>
      <p class="mx-auto mt-2 max-w-[440px] text-[14px] leading-[1.7] text-ink-2">
        用量来自 Claude Code、Codex 在这台电脑上的历史记录。点右上角「立即扫描」读取一次，或者调宽时间范围。
      </p>
    </div>
    <template v-else-if="view === 'overview'">
    <div v-for="(row, rowIndex) in kpiRows" :key="rowIndex" class="grid grid-cols-2 gap-3.5 lg:grid-cols-5">
      <div v-for="kpi in row" :key="kpi.key" class="flex flex-col gap-2 rounded-2xl bg-card px-5 pb-3.5 pt-4 shadow-card" :title="kpi.note || undefined">
        <div class="text-[13px] text-ink-2">{{ kpi.label }}</div>
        <span v-if="showSkeleton && kpi.value === '—'" class="h-6 w-24 animate-pulse rounded bg-track-2"></span>
        <span v-else class="font-num text-[24px] font-medium leading-none tracking-[-0.02em]" :class="kpi.tone">{{ kpi.value }}</span>
        <span v-if="kpi.details.length" class="font-num text-[11px]" :class="kpi.detailTone">
          <template v-for="(part, index) in kpi.details" :key="index"><span v-if="index"> · </span>{{ part }}</template>
        </span>
      </div>
    </div>

    <div class="grid grid-cols-1 gap-3.5 xl:grid-cols-2">
      <TrendCard :buckets="dashboard.dailyBuckets || []" :timezone="timezone" />
      <HeatmapCard :cells="dashboard.heatmap || []" :timezone="timezone" />
    </div>

    <div class="grid grid-cols-1 gap-3.5 xl:grid-cols-2">
      <DonutCard
        v-for="item in LOCAL_DIMENSIONS"
        :key="item.dimension"
        :rankings="dashboard.rankings || []"
        :dimension="item.dimension"
        :title="item.title"
        :icon="item.icon"
      />
    </div>
    </template>
    <RecordsTable v-else :api="usageApi" :filter="recordsFilter" />
  </div>
</template>
