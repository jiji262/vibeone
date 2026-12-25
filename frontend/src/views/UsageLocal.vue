<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ownKeyArt from "@/assets/illustrations/own-key.png";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import FilterMenu from "@/components/usage/FilterMenu.vue";
import AnnualBanner from "@/components/usage/annual/AnnualBanner.vue";
import AnnualButton from "@/components/usage/annual/AnnualButton.vue";
import ConversionBanner from "@/components/usage/local/ConversionBanner.vue";
import DonutCard from "@/components/usage/local/DonutCard.vue";
import HeatmapCard from "@/components/usage/local/HeatmapCard.vue";
import RangePills from "@/components/usage/local/RangePills.vue";
import ScanBanner from "@/components/usage/local/ScanBanner.vue";
import RecordsTable from "@/components/usage/local/RecordsTable.vue";
import TrendCard from "@/components/usage/local/TrendCard.vue";
import UsageExportButton from "@/components/usage/local/UsageExportButton.vue";
import { useUsageConversion } from "@/composables/useUsageConversion";
import { usageApi } from "@/services/usageApi.js";
import { kpiCostState, scanCompletionMessage } from "@/state/usageCostView.js";
import { scanRequest, transportFilter } from "@/state/usageDashboard.js";
import { LOCAL_DIMENSIONS, localKpiRows } from "@/state/usageLocalModel.js";
import {
  clearLiveScanProgress,
  getLiveScanProgress,
  recordLiveScanProgress,
} from "@/state/usageScanCache.js";
import {
  createManualScanController,
  createScanTracker,
  mergeScanSources,
  scanAborted,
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
// 打开页面前 MainLayout 已经收到的实时进度事件先注入本页 store,
// 再叠加 Health/Dashboard 快照,切进页面即刻展示进度而不必等下一条节流事件。
for (const cached of getLiveScanProgress()) {
  if (cached.eventCursor !== null) {
    store.applyScanProgress(cached);
  } else {
    store.scanProgress[cached.sourceID] = cached;
  }
}
const dashboard = computed(() => store.dashboard || {});
const converting = useUsageConversion({
  health: () => store.health,
  poll: store.loadHealth,
  onFinished: () => { void store.retry(); },
});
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
// 事件流 + Health/Dashboard 快照多源合并:打开页面时缓存事件与快照先把横幅立起来,事件流随后接管。
watch(() => JSON.stringify(store.scanProgress), () => {
  for (const progress of Object.values(store.scanProgress || {})) {
    recordLiveScanProgress(progress);
  }
});
watch(() => JSON.stringify([store.scanProgress, store.health?.scanProgress, store.dashboard?.health?.scanProgress]), () => {
  scanRows.value = scanTracker.update(
    mergeScanSources(store.scanProgress, store.health?.scanProgress, store.dashboard?.health?.scanProgress),
  );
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
// 只有在 dashboard 已返回且仍全为 "—" 时才算首扫骨架期,避免 loadHealth 早于
// loadDashboard 返回的瞬间把纯跳过快照短暂当成首扫横幅并随后误弹「扫描完成」。
const firstScanEmpty = computed(() => Boolean(store.dashboard) && showSkeleton.value);
// 自动增量扫描在纯跳过时保持静默；有真实摄入/已确认待处理文件或用户主动点击后始终显示。
const bannerRows = computed(() => visibleScanRows(scanRows.value, firstScanEmpty.value, scanActive.value));
// 快速统计出数后,扫描横幅降调为「后台补全」——数字已在,进度只关乎精确化。
const scanRefining = computed(() => bannerRows.value.length > 0 && !showSkeleton.value);
// 空态:没有扫描在跑、所选范围内也没有任何用量时,用插画代替一屏零值。
const usageEmpty = computed(() => Boolean(store.dashboard) && !store.error && !scanBusy.value && !scanActive.value
  && bannerRows.value.length === 0 && !(dashboard.value.kpis || []).some((kpi) => Number(kpi?.value) > 0));
// 扫描收尾提示:横幅从「有进度」变为「无进度」且底层扫描确实已结束时亮一条完成横幅,10s 自淡出。
// 盯的是可见行:横幅根本没出现过的静默扫描,不值得一条"完成"提示。
const scanFinished = ref(false);
let finishedTimer = null;
function hideScanFinished() {
  scanFinished.value = false;
  if (finishedTimer) window.clearTimeout(finishedTimer);
  finishedTimer = null;
}
function showScanFinished() {
  hideScanFinished();
  scanFinished.value = true;
  finishedTimer = window.setTimeout(hideScanFinished, 10_000);
}
watch(bannerRows, (entries, previous) => {
  // 各来源依次扫描:前一个收尾、后一个还没报进度时行会短暂变空,新进度一来就撤掉完成提示。
  if (entries.length > 0) {
    hideScanFinished();
    return;
  }
  // scanError 只反映手动扫描;后台扫描失败看各来源的终态,没扫完不能说「完成」。
  if ((previous?.length || 0) > 0 && scanRows.value.length === 0
    && !scanPaused.value && !scanActive.value && !scanError.value && !scanAborted(store.scanProgress)) {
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
  if (state.status === "submitting") hideScanFinished();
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

async function pauseScan() {
  clearLiveScanProgress();
  const result = await manualScan.pause();
  void store.loadHealth();
  return result;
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
    void store.loadHealth();
  }
});

const PRIMARY_KPI_DOT = {
  estimated_cost_micro_usd: "bg-cost",
  tokens: "bg-dot",
  input_tokens: "bg-info",
  output_tokens: "bg-output",
  cache_tokens: "bg-cache",
};

const primaryKpis = computed(() => kpiRows.value[0] || []);
const secondaryKpis = computed(() => kpiRows.value[1] || []);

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
  <div class="flex h-full min-h-0 flex-col">
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto flex w-full max-w-[1220px] flex-col gap-5 px-7 pb-10 pt-7 xl:px-10">
        <!-- ── 页头与时间/多维筛选控制舱 ── -->
        <header class="atr-surface-hero flex flex-col gap-5 rounded-2xl border border-hairline px-7 py-6 shadow-hero">
          <div class="flex flex-wrap items-center justify-between gap-4">
            <div class="min-w-0">
              <span class="rounded-badge border border-hairline bg-well/80 px-2.5 py-0.5 font-num text-[10.5px] font-semibold tracking-[0.14em] text-ink-3">LOCAL USAGE TELEMETRY</span>
              <h1 class="mt-2.5 text-[28px] font-semibold tracking-[-0.024em] text-ink">本机用量</h1>
              <p class="mt-1 text-[14.5px] text-ink-2">
                <span>聚合 Claude Code、Codex 的本机会话历史与费用估算</span> ·
                <button
                  type="button"
                  class="cursor-pointer rounded px-1 font-semibold text-accent-ink outline-none transition hover:brightness-110 focus-visible:shadow-ring"
                  @click="router.push('/clients/cursor/usage')"
                >Grok Build 用量 →</button>
              </p>
            </div>
            <div class="flex flex-wrap items-center gap-2.5">
              <SegmentedControl :model-value="view" :options="VIEW_OPTIONS" aria-label="用量视图" @update:model-value="setView" />
              <AnnualButton @click="router.push('/usage/annual')" />
              <UsageExportButton :query="store.query" />
              <button
                type="button"
                class="center-row h-[36px] cursor-pointer gap-1.5 rounded-md border border-accent bg-accent px-4 text-[13.5px] font-semibold text-accent-on shadow-soft outline-none transition hover:brightness-[1.06] active:scale-[0.985] focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-60"
                :disabled="scanBusy || scanActive || converting"
                @click="scanNow"
              >
                <span class="icon-[mdi--refresh] text-[16px]" :class="{ 'animate-spin': scanBusy || scanActive }"></span>
                {{ scanLabel }}
              </button>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2.5 border-t border-hairline pt-4">
            <RangePills
              :model-value="store.query.range"
              :fromUTC="store.query.fromUTC || ''"
              :toUTC="store.query.toUTC || ''"
              @update:model-value="setRange"
              @apply-custom="setCustomRange"
            />
            <div class="ml-auto flex flex-wrap items-center gap-2">
              <FilterMenu label="工具" :options="optionsFor('tool')" :model-value="store.query.tools" @update:model-value="setDimension('tools', $event)" />
              <FilterMenu label="模型" :options="optionsFor('model')" :model-value="store.query.models" @update:model-value="setDimension('models', $event)" />
              <FilterMenu label="项目" :options="optionsFor('project')" :model-value="store.query.projects" @update:model-value="setDimension('projects', $event)" />
              <FilterMenu label="终端" :options="optionsFor('terminal')" :model-value="store.query.terminals" @update:model-value="setDimension('terminals', $event)" />
            </div>
          </div>
        </header>

        <div v-if="!converting && (scanError || store.error)" class="rounded-xl border border-danger-edge bg-danger-surface px-4 py-3 text-[13.5px] text-danger-deepink">
          {{ scanError || store.error }}
        </div>

        <ScanBanner :rows="scanPaused ? [] : bannerRows" :paused="scanPaused" :busy="scanBusy" :refining="scanRefining" :status="scanStatus" @pause="pauseScan" @resume="scanNow" />

        <div v-if="scanFinished" class="flex items-center gap-2.5 rounded-xl border border-accent/35 bg-accent-tint px-5 py-3.5 shadow-soft">
          <span class="icon-[mdi--check] text-[17px] text-accent-ink"></span>
          <span class="text-[13.5px] font-semibold text-accent-ink">本机历史扫描完成</span>
          <span class="text-[12.5px] text-accent-ink">{{ scanCompletionText }}</span>
          <button type="button" class="center-row ml-auto size-6 cursor-pointer rounded border border-transparent text-accent-ink outline-none hover:border-hairline hover:bg-card focus-visible:shadow-ring" @click="scanFinished = false">
            <span class="icon-[ic--round-close] text-[15px]"></span>
          </button>
        </div>

        <AnnualBanner v-if="!converting" :shown="view === 'overview'" :scanning="bannerRows.length > 0" />

        <ConversionBanner v-if="converting" />
        <div v-else-if="view === 'overview' && usageEmpty" class="rounded-2xl border border-dashed border-dash bg-card px-8 py-14 text-center shadow-soft">
          <img :src="ownKeyArt" alt="一把钥匙连着一只计量表的示意图" class="atr-art mx-auto w-[300px]" />
          <div class="mt-5 text-[19px] font-semibold tracking-[-0.015em] text-ink">这段时间还没有用量</div>
          <p class="mx-auto mt-2 max-w-[440px] text-[14px] leading-[1.7] text-ink-2">
            用量来自 Claude Code、Codex 在这台电脑上的历史记录。点右上角「立即扫描」读取一次，或者调宽时间范围。
          </p>
        </div>

        <template v-else-if="view === 'overview'">
          <!-- 主指标带：纯静卡片面 + 语义色点，保持清晰留白与无顶边色条 -->
          <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-5">
            <div
              v-for="kpi in primaryKpis"
              :key="kpi.key"
              class="flex flex-col gap-2.5 rounded-2xl border border-hairline bg-card px-5 py-4 shadow-soft transition-colors hover:border-hairline-strong"
              :title="kpi.note || undefined"
            >
              <div class="center-row gap-2 text-[12.5px] font-medium text-ink-2">
                <span class="size-2 shrink-0 rounded-full" :class="PRIMARY_KPI_DOT[kpi.key] || 'bg-dot'"></span>
                <span>{{ kpi.label }}</span>
              </div>
              <span v-if="showSkeleton && kpi.value === '—'" class="h-7 w-24 animate-pulse rounded bg-track-2"></span>
              <span v-else class="font-num text-[26px] font-semibold leading-none tracking-[-0.025em]" :class="kpi.tone">{{ kpi.value }}</span>
              <span v-if="kpi.details.length" class="font-num text-[11.5px] leading-[1.45]" :class="kpi.detailTone">
                <template v-for="(part, index) in kpi.details" :key="index"><span v-if="index"> · </span>{{ part }}</template>
              </span>
            </div>
          </div>

          <!-- 次级活动账本：时长、会话与消息密度合并为圆角单框表，拉开主次层级 -->
          <div
            v-if="secondaryKpis.length"
            class="grid grid-cols-2 divide-x divide-y divide-hairline overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft lg:grid-cols-5 lg:divide-y-0"
          >
            <div
              v-for="kpi in secondaryKpis"
              :key="kpi.key"
              class="flex flex-col gap-1 bg-well/35 px-5 py-3.5"
              :title="kpi.note || undefined"
            >
              <div class="text-[12px] font-medium text-ink-3">{{ kpi.label }}</div>
              <span v-if="showSkeleton && kpi.value === '—'" class="h-5 w-16 animate-pulse rounded bg-track-2"></span>
              <span v-else class="font-num text-[19px] font-semibold leading-snug tracking-[-0.015em]" :class="kpi.tone">{{ kpi.value }}</span>
            </div>
          </div>

          <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
            <TrendCard :buckets="dashboard.dailyBuckets || []" :timezone="timezone" />
            <HeatmapCard :cells="dashboard.heatmap || []" :timezone="timezone" />
          </div>

          <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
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
    </div>
  </div>
</template>
