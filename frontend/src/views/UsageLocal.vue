<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import FilterMenu from "@/components/usage/FilterMenu.vue";
import DonutCard from "@/components/usage/local/DonutCard.vue";
import HeatmapCard from "@/components/usage/local/HeatmapCard.vue";
import RangePills from "@/components/usage/local/RangePills.vue";
import RecordsTable from "@/components/usage/local/RecordsTable.vue";
import TrendCard from "@/components/usage/local/TrendCard.vue";
import { usageApi } from "@/services/usageApi.js";
import { scanRequest, transportFilter } from "@/state/usageDashboard.js";
import { LOCAL_DIMENSIONS, localKpiRows } from "@/state/usageLocalModel.js";
import { toUsageParams } from "@/state/usageQuery.js";
import { createUsageStore } from "@/state/usageState.js";

// 本机用量页:布局对齐 vibecafe.ai/usage(KPI 两排→趋势/热力→四张分布→详细记录),
// 皮肤完全走 Atrium token。数据来自本地采集(claude-code/codex 历史 + Relay 捕获)。
const store = createUsageStore(usageApi);
const kpiRows = computed(() => localKpiRows(store.dashboard?.kpis));
const dashboard = computed(() => store.dashboard || {});
const timezone = computed(() => store.query.timezone);
const scanBusy = ref(false);
const scanError = ref("");

// 详细记录与 dashboard 用同一份清洗后的 filter:后端是 DisallowUnknownFields 的
// 严格解码,transportFilter 只保留 DashboardFilter 认识的字段——直接把 range/
// pricingMode 等前端态传过去会整个请求被拒。深拷贝防止子组件 watch 引用比较失真。
const recordsFilter = computed(() => JSON.parse(JSON.stringify(transportFilter(toUsageParams(store.query)))));

const scanEntries = computed(() => Object.entries(store.scanProgress || {})
  .filter(([, progress]) => progress && progress.total > 0 && progress.completed < progress.total));

function setRange(range) {
  store.setQuery({ ...store.query, range });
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

async function scanNow() {
  if (scanBusy.value) return;
  scanBusy.value = true;
  scanError.value = "";
  try {
    await usageApi.scan(scanRequest());
  } catch (error) {
    scanError.value = error instanceof Error ? error.message : String(error);
  } finally {
    scanBusy.value = false;
  }
}

let refreshTimer = null;
watch(scanEntries, (entries) => {
  // 扫描进行中每 5s 刷一次总览;结束后停止。事件流本身会推进 scanProgress。
  if (entries.length > 0 && !refreshTimer) {
    refreshTimer = setInterval(() => void store.loadDashboard(), 5000);
  } else if (entries.length === 0 && refreshTimer) {
    clearInterval(refreshTimer);
    refreshTimer = null;
    void store.loadDashboard();
  }
});

onMounted(() => {
  void store.loadDashboard();
  void store.reconnectEvents?.();
});
onBeforeUnmount(() => {
  if (refreshTimer) clearInterval(refreshTimer);
  store.dispose();
});
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto p-5 [&>*]:shrink-0">
    <div class="flex flex-wrap items-center gap-2.5">
      <h1 class="text-[19px] font-semibold text-ink">用量</h1>
      <span class="font-num text-[12px] text-ink-3">本机历史 · claude-code / codex</span>
      <div class="ml-auto flex items-center gap-2.5">
        <button
          type="button"
          class="center-row h-[36px] gap-1.5 rounded bg-accent px-4 text-[13.5px] font-medium text-accent-on transition-opacity disabled:opacity-60"
          :disabled="scanBusy"
          @click="scanNow"
        >
          <span class="icon-[mdi--refresh] text-[16px]" :class="{ 'animate-spin': scanBusy }"></span>
          立即扫描
        </button>
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-2.5">
      <RangePills :model-value="store.query.range" @update:model-value="setRange" />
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

    <div v-for="[sourceID, progress] in scanEntries" :key="sourceID" class="flex items-center gap-3 rounded-xl bg-well px-4 py-2.5">
      <span class="icon-[mingcute--loading-fill] animate-spin text-[15px] text-accent-ink"></span>
      <span class="text-[13px] text-ink-1">正在扫描本地历史 · {{ sourceID }}</span>
      <span class="ml-auto font-num text-[12.5px] text-ink-2">{{ progress.completed }}/{{ progress.total }}</span>
      <span class="h-[6px] w-40 overflow-hidden rounded-full bg-track-2">
        <span class="block h-full rounded-full bg-accent transition-[width]" :style="{ width: `${Math.min(100, (progress.completed / progress.total) * 100)}%` }"></span>
      </span>
    </div>

    <div v-for="(row, rowIndex) in kpiRows" :key="rowIndex" class="grid grid-cols-2 gap-3.5 lg:grid-cols-5">
      <div v-for="kpi in row" :key="kpi.key" class="flex flex-col gap-2 rounded-2xl bg-card px-5 pb-3.5 pt-4 shadow-card">
        <div class="text-[13px] text-ink-2">{{ kpi.label }}</div>
        <span class="font-num text-[24px] font-medium leading-none tracking-[-0.02em]" :class="kpi.tone">{{ kpi.value }}</span>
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

    <RecordsTable :api="usageApi" :filter="recordsFilter" />
  </div>
</template>
