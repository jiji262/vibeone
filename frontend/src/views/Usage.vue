<script setup>
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import Switch from "@/components/ui/Switch.vue";
import Tooltip from "@/components/ui/Tooltip.vue";
import Sparkline from "@/components/usage/Sparkline.vue";
import UsageBarChart from "@/components/usage/UsageBarChart.vue";
import ModelBreakdown from "@/components/usage/ModelBreakdown.vue";
import FilterMenu from "@/components/usage/FilterMenu.vue";
import RecentEvents from "@/components/usage/RecentEvents.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, saveIncludeCacheWriteInHitRate, syncHomeMetrics } from "@/state/appState";
import {
  cacheHitRates,
  deriveTokens,
  estimateCost,
  estimateCostByModels,
  formatCompact,
  formatFull,
  formatPercent,
  formatUSD,
  rate,
  splitCompact,
  sumDays,
  sumModels,
} from "@/state/usageMetrics";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted, ref } from "vue";

const message = useMessage();

const RANGE_OPTIONS = [
  { label: "今天", value: "today" },
  { label: "近 7 天", value: "7d" },
  { label: "近 30 天", value: "30d" },
  { label: "全部", value: "all" },
];
const CHART_MAX_DAYS = 14;

const activeRange = ref("7d");
const modelFilter = ref([]);
const providerFilter = ref([]);
// 模型 / 渠道筛选只能作用于带归属的记录，升级前的历史请求不在其中。
const filtersActive = computed(() => modelFilter.value.length > 0 || providerFilter.value.length > 0);

const modelOptions = computed(() =>
  [...new Set((appState.homeMetrics.models || []).map((model) => model.model).filter(Boolean))].sort());
const providerOptions = computed(() =>
  [...new Set((appState.homeMetrics.models || []).map((model) => model.provider).filter(Boolean))].sort());

function matchesFilters(model) {
  if (modelFilter.value.length && !modelFilter.value.includes(model.model)) return false;
  if (providerFilter.value.length && !providerFilter.value.includes(model.provider)) return false;
  return true;
}

// 把模型桶合并回「一天的计数」形状，筛选打开后 KPI / 图表都用它。
function countersFromModels(models) {
  return models.reduce((total, model) => ({
    providerCalls: total.providerCalls + toNumberSafe(model.providerCalls),
    turnsTotal: 0,
    validTurnsTotal: 0,
    invalidTurnsTotal: 0,
    cacheReadTokens: total.cacheReadTokens + toNumberSafe(model.cacheReadTokens),
    cacheWriteTokens: total.cacheWriteTokens + toNumberSafe(model.cacheWriteTokens),
    promptTokensTotal: total.promptTokensTotal + toNumberSafe(model.promptTokensTotal),
    requestTokensTotal: total.requestTokensTotal + toNumberSafe(model.requestTokensTotal),
  }), {
    providerCalls: 0,
    turnsTotal: 0,
    validTurnsTotal: 0,
    invalidTurnsTotal: 0,
    cacheReadTokens: 0,
    cacheWriteTokens: 0,
    promptTokensTotal: 0,
    requestTokensTotal: 0,
  });
}

function toNumberSafe(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}
const rangeLabel = computed(() => RANGE_OPTIONS.find((option) => option.value === activeRange.value)?.label || "");
const expandedDate = ref("");

// 按日桶由 Go 侧以 UTC 日期归档（usage_store.go），这里的时间段筛选必须同口径，
// 否则本地时区跨零点时会把同一天的量算到相邻两格里。
function shiftDate(dateText, days) {
  const date = new Date(`${dateText}T00:00:00Z`);
  date.setUTCDate(date.getUTCDate() + days);
  return date.toISOString().slice(0, 10);
}

function utcToday() {
  return new Date().toISOString().slice(0, 10);
}

// 每一天都补齐派生口径：非缓存输入与输出都是从 prompt/request 合计反推的。
const days = computed(() =>
  (appState.homeMetrics.daily || []).map((day) => {
    const models = (day.models || []).filter(matchesFilters);
    const source = filtersActive.value ? { ...countersFromModels(models), date: day.date } : day;
    const tokens = deriveTokens(source);
    return {
      ...source,
      ...tokens,
      date: day.date,
      models,
      total: tokens.request,
      hitRate: cacheHitRates(tokens).default,
      cost: estimateCostByModels(models, tokens).total,
    };
  }),
);

const rangeLength = computed(() => {
  if (activeRange.value === "today") return 1;
  if (activeRange.value === "7d") return 7;
  if (activeRange.value === "30d") return 30;
  return 0;
});

function daysWithin(endDate, length) {
  if (length <= 0) return days.value;
  const start = shiftDate(endDate, -(length - 1));
  return days.value.filter((day) => day.date >= start && day.date <= endDate);
}

const selectedDays = computed(() => daysWithin(utcToday(), rangeLength.value));
const previousDays = computed(() => {
  if (rangeLength.value <= 0) return [];
  return daysWithin(shiftDate(utcToday(), -rangeLength.value), rangeLength.value);
});

// 「全部」用 usage.json 的总计，它比按日桶更权威（按日桶可能被裁剪过）。
const currentTotals = computed(() => {
  if (filtersActive.value) return sumDays(selectedDays.value);
  return activeRange.value === "all" ? appState.homeMetrics : sumDays(selectedDays.value);
});
const currentTokens = computed(() => deriveTokens(currentTotals.value));
const currentModels = computed(() => {
  if (activeRange.value === "all" && !filtersActive.value) {
    return appState.homeMetrics.models || [];
  }
  return sumModels(selectedDays.value);
});

// 明细按当前时间段与筛选过一遍；事件带时间戳，能直接按范围切。
const currentEvents = computed(() => {
  const events = appState.homeMetrics.recentEvents || [];
  const length = rangeLength.value;
  const start = length > 0 ? shiftDate(utcToday(), -(length - 1)) : "";
  return events.filter((event) => {
    if (start && String(event.at).slice(0, 10) < start) return false;
    if (modelFilter.value.length && !modelFilter.value.includes(event.model)) return false;
    if (providerFilter.value.length && !providerFilter.value.includes(event.provider)) return false;
    return true;
  });
});
const previousTokens = computed(() => deriveTokens(sumDays(previousDays.value)));

const includeCacheWrite = computed(() => appState.includeCacheWriteInHitRate);
const hitRates = computed(() => cacheHitRates(currentTokens.value));
const currentHitRate = computed(() => (includeCacheWrite.value ? hitRates.value.withWrite : hitRates.value.default));
const altHitRate = computed(() => (includeCacheWrite.value ? hitRates.value.default : hitRates.value.withWrite));
const cost = computed(() => estimateCostByModels(currentModels.value, currentTokens.value));
const previousCost = computed(() => estimateCost(previousTokens.value));

const chartDays = computed(() => {
  const list = activeRange.value === "all" ? days.value.slice(-CHART_MAX_DAYS) : selectedDays.value;
  return list.length > 0 ? list : [];
});
const chartTruncated = computed(() => activeRange.value === "all" && days.value.length > CHART_MAX_DAYS);

const tableRows = computed(() => [...selectedDays.value].reverse());
const updatedAtText = computed(() => {
  const raw = appState.homeMetrics.updatedAt;
  if (!raw) return "";
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return "";
  return `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
});

function deltaText(current, previous, unit = "%") {
  if (!previousDays.value.length || !Number.isFinite(previous) || previous <= 0) return null;
  const delta = ((current - previous) / previous) * 100;
  if (!Number.isFinite(delta)) return null;
  const sign = delta >= 0 ? "+" : "−";
  return { text: `${sign}${Math.abs(delta).toFixed(1)}${unit}`, up: delta >= 0 };
}

function sparkValues(pick) {
  return days.value.slice(-7).map(pick);
}

const kpis = computed(() => {
  const previousTurns = sumDays(previousDays.value).turnsTotal;
  const previousHit = cacheHitRates(previousTokens.value).default;
  const hitDelta = previousDays.value.length && previousHit !== null && currentHitRate.value !== null
    ? { text: `${currentHitRate.value >= previousHit ? "+" : "−"}${Math.abs((currentHitRate.value - previousHit) * 100).toFixed(1)}pt`, up: currentHitRate.value >= previousHit }
    : null;
  const tokens = splitCompact(currentTokens.value.request);
  return [
    {
      key: "calls",
      label: "请求数",
      value: formatFull(currentTotals.value.providerCalls ?? sumDays(selectedDays.value).providerCalls),
      unit: "",
      delta: deltaText(
        currentTotals.value.providerCalls ?? 0,
        sumDays(previousDays.value).providerCalls,
      ),
      spark: sparkValues((day) => day.providerCalls),
    },
    {
      key: "turns",
      label: "对话轮次",
      value: filtersActive.value ? "—" : formatFull(currentTotals.value.turnsTotal),
      unit: "",
      delta: deltaText(currentTotals.value.turnsTotal, previousTurns),
      spark: sparkValues((day) => day.turnsTotal),
    },
    {
      key: "tokens",
      label: "Token 总量",
      value: tokens.value,
      unit: tokens.unit,
      delta: deltaText(currentTokens.value.request, previousTokens.value.request),
      spark: sparkValues((day) => day.total),
    },
    {
      key: "input",
      label: "输入",
      value: splitCompact(currentTokens.value.input).value,
      unit: splitCompact(currentTokens.value.input).unit,
      delta: null,
      spark: sparkValues((day) => day.input),
    },
    {
      key: "output",
      label: "输出",
      value: splitCompact(currentTokens.value.output).value,
      unit: splitCompact(currentTokens.value.output).unit,
      delta: null,
      spark: sparkValues((day) => day.output),
    },
    {
      key: "cacheRead",
      label: "缓存读取",
      value: splitCompact(currentTokens.value.cacheRead).value,
      unit: splitCompact(currentTokens.value.cacheRead).unit,
      delta: null,
      spark: sparkValues((day) => day.cacheRead),
    },
    {
      key: "cost",
      label: "估算成本",
      value: formatUSD(cost.value.total),
      unit: "",
      delta: deltaText(cost.value.total, previousCost.value.total),
      spark: sparkValues((day) => day.cost),
    },
    {
      key: "hit",
      label: "缓存命中率",
      value: formatPercent(currentHitRate.value),
      unit: "%",
      delta: hitDelta,
      spark: sparkValues((day) => (day.hitRate || 0) * 100),
      progress: currentHitRate.value,
    },
  ];
});

async function handleRefresh() {
  await syncHomeMetrics().catch(() => {});
  message.success("已重新扫描本机记录");
}

async function handleToggleScope(value) {
  const result = await saveIncludeCacheWriteInHitRate(value);
  if (!result?.ok) {
    await showModal({ title: "保存失败", content: result?.error || "口径切换未能保存", showCancel: false });
  }
}

function handleCopyCSV() {
  const header = "date,provider_calls,turns,valid_turns,invalid_turns,input,output,cache_read,cache_write,total,est_cost_usd";
  const lines = tableRows.value.map((day) => [
    day.date,
    day.providerCalls,
    day.turnsTotal,
    day.validTurnsTotal,
    day.invalidTurnsTotal,
    day.input,
    day.output,
    day.cacheRead,
    day.cacheWrite,
    day.total,
    day.cost.toFixed(4),
  ].join(","));
  copyTextToClipboard([header, ...lines].join("\n"));
  message.success(`已复制 ${lines.length} 行 CSV 到剪贴板`);
}

function toggleRow(date) {
  expandedDate.value = expandedDate.value === date ? "" : date;
}

function shareOfTotal(day) {
  const total = selectedDays.value.reduce((sum, item) => sum + item.total, 0);
  return total > 0 ? Math.round((day.total / total) * 100) : 0;
}

onMounted(() => {
  void syncHomeMetrics().catch(() => {});
});
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <header class="flex flex-wrap items-end gap-x-5 gap-y-3 px-6 pb-[18px] pt-6 xl:px-10">
      <div class="min-w-0">
        <h1 class="text-[26px] font-semibold tracking-[-0.02em]">用量</h1>
        <div v-if="updatedAtText" class="mt-[5px] text-[14px] text-ink-2">更新于 {{ updatedAtText }}</div>
      </div>
      <div class="ml-auto flex flex-wrap items-center gap-2.5">
        <FilterMenu v-model="modelFilter" label="模型" :options="modelOptions" />
        <FilterMenu v-model="providerFilter" label="渠道" :options="providerOptions" />
        <SegmentedControl v-model="activeRange" :options="RANGE_OPTIONS" aria-label="统计时间段" />
        <Button variant="secondary" size="md" @click="handleCopyCSV">复制 CSV</Button>
        <Button variant="secondary" size="md" :disabled="appState.homeMetricsLoading" @click="handleRefresh">
          <span class="icon-[mdi--refresh] text-[15px]" :class="{ 'atr-spin': appState.homeMetricsLoading }"></span>
        </Button>
      </div>
    </header>

    <!-- [&>*]:shrink-0：滚动容器是 flex column，不锁死收缩的话卡片会被压扁而不是撑出滚动条 -->
    <div class="flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto px-6 pb-7 xl:px-10 [&>*]:shrink-0">
      <div v-if="appState.homeMetricsError" class="rounded-lg bg-danger-surface px-4 py-3 text-[13.5px] text-danger-ink">
        {{ appState.homeMetricsError }}
      </div>
      <div v-if="filtersActive" class="rounded-lg bg-well px-4 py-2.5 text-[13px] text-ink-2">
        筛选只作用于带模型归属的记录，轮次无法按模型拆分
      </div>

      <!-- KPI -->
      <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
        <div v-for="kpi in kpis" :key="kpi.key" class="flex flex-col gap-2 rounded-2xl bg-card px-5 pb-3.5 pt-4 shadow-card">
          <div class="flex items-center text-[13px] text-ink-2">
            {{ kpi.label }}
            <span
              v-if="kpi.delta"
              class="center-row ml-auto h-5 rounded-full px-2 font-num text-[11.5px] font-medium"
              :class="kpi.delta.up ? 'bg-accent-tint text-accent-deepink' : 'bg-chip text-ink-2'"
            >{{ kpi.delta.text }}</span>
          </div>
          <div class="flex items-end gap-3">
            <span class="font-num text-[26px] font-medium leading-none tracking-[-0.02em]">
              {{ kpi.value }}<span v-if="kpi.unit" class="text-[15px] text-ink-3">{{ kpi.unit }}</span>
            </span>
            <span v-if="kpi.progress !== undefined" class="ml-auto mb-[7px] h-[7px] w-[96px] overflow-hidden rounded-full bg-track-2">
              <span class="block h-full rounded-full bg-accent" :style="{ width: `${(kpi.progress || 0) * 100}%` }"></span>
            </span>
            <Sparkline v-else class="ml-auto" :values="kpi.spark" />
          </div>
        </div>
      </div>

      <!-- 每日构成 + 缓存命中率 -->
      <div class="grid grid-cols-1 gap-3.5 lg:grid-cols-[1fr_330px]">
        <div class="flex flex-col rounded-3xl bg-card px-[26px] pb-[18px] pt-5 shadow-card">
          <div class="flex items-baseline gap-3.5">
            <span class="text-[15px] font-semibold">Token 构成 · 每日</span>
            <span v-if="chartTruncated" class="text-[12.5px] text-ink-3">只画最近 {{ CHART_MAX_DAYS }} 天</span>
            <span class="ml-auto flex gap-3.5 text-[13px] text-ink-2">
              <span class="center-row gap-1.5"><span class="size-[9px] rounded-[3px] bg-accent"></span>缓存读取</span>
              <span class="center-row gap-1.5"><span class="size-[9px] rounded-[3px] bg-chartIn"></span>输入</span>
              <span class="center-row gap-1.5"><span class="size-[9px] rounded-[3px] bg-info"></span>输出</span>
            </span>
          </div>
          <UsageBarChart v-if="chartDays.length" :days="chartDays" />
          <div v-else class="flex flex-1 items-center justify-center py-12 text-[13.5px] text-ink-3">
            这个时间段还没有记录
          </div>
        </div>

        <div class="flex flex-col rounded-3xl bg-card px-6 pb-[18px] pt-5 shadow-card">
          <div class="center-row gap-2 text-[15px] font-semibold">
            缓存命中率
            <span class="font-num text-[11.5px] font-medium tracking-[0.1em] text-ink-3">{{ rangeLabel }}</span>
            <Tooltip content="缓存读取 /（缓存读取 + 非缓存输入）。打开右下角开关会把缓存创建也计入分母。中继页那张卡是「累计」口径，时间段不同数值自然不同。" />
          </div>
          <div class="mt-4 flex items-center gap-5">
            <span
              class="grid size-[108px] shrink-0 place-items-center rounded-full"
              :style="{ background: `conic-gradient(rgb(var(--atr-accent)) 0 ${(currentHitRate || 0) * 100}%, rgb(var(--atr-track)) ${(currentHitRate || 0) * 100}% 100%)` }"
            >
              <span class="grid size-[82px] place-items-center rounded-full bg-card">
                <span class="whitespace-nowrap font-num text-[23px] font-medium tracking-[-0.02em]">
                  {{ formatPercent(currentHitRate) }}<span class="text-[12px] text-ink-3">%</span>
                </span>
              </span>
            </span>
            <div class="flex min-w-0 flex-col gap-2.5">
              <span class="flex flex-col gap-0.5">
                <span class="text-[12.5px] text-ink-2">缓存读取</span>
                <span class="font-num text-[15px] font-medium">{{ formatCompact(currentTokens.cacheRead) }}</span>
              </span>
              <span class="flex flex-col gap-0.5">
                <span class="text-[12.5px] text-ink-2">非缓存输入</span>
                <span class="font-num text-[15px] font-medium">{{ formatCompact(currentTokens.input) }}</span>
              </span>
            </div>
          </div>
          <div class="mt-auto flex items-center gap-3 pt-3.5">
            <Switch
              bare
              compact
              label="把缓存创建计入分母"
              :enabled="includeCacheWrite"
              @change="handleToggleScope"
            />
            <span class="text-[13px] leading-[1.45] text-ink-2">
              把缓存创建计入分母<br />
              <span class="text-ink-3">口径切换后为 {{ formatPercent(altHitRate) }}%</span>
            </span>
          </div>
        </div>
      </div>

      <ModelBreakdown :models="currentModels" />

      <RecentEvents :events="currentEvents" />

      <!-- 按天 -->
      <div class="flex flex-col overflow-hidden rounded-3xl bg-card shadow-card">
        <div class="flex items-baseline gap-3.5 px-[26px] pb-3 pt-[18px]">
          <span class="text-[17px] font-semibold tracking-[-0.01em]">按天</span>
          <span class="text-[13px] text-ink-3">点行展开构成</span>
          <span class="ml-auto font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">合计 {{ formatUSD(cost.total) }}</span>
        </div>
        <div class="grid grid-cols-[1fr_72px_1fr_88px_96px_30px] xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px] gap-3.5 px-[26px] pb-2.5 font-num text-[11.5px] font-medium tracking-[0.12em] text-ink-3">
          <span>日期</span><span class="hidden text-right xl:block">请求</span><span class="text-right">轮次</span><span>TOKEN 占比</span>
          <span class="text-right">命中率</span><span class="text-right">估算</span><span></span>
        </div>

        <div class="pb-2">
          <div v-for="day in tableRows" :key="day.date">
            <button
              type="button"
              class="grid w-full grid-cols-[1fr_72px_1fr_88px_96px_30px] xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px] items-center gap-3.5 border-t border-grid px-[26px] py-3 text-left transition-colors hover:bg-well"
              @click="toggleRow(day.date)"
            >
              <span class="font-num text-[14px] font-medium">{{ day.date }}</span>
              <span class="hidden text-right font-num text-[14px] xl:block">{{ day.providerCalls }}</span>
              <span class="text-right font-num text-[14px]">{{ day.turnsTotal }}</span>
              <span class="h-[7px] overflow-hidden rounded-full bg-track-2">
                <span class="block h-full rounded-full bg-accent" :style="{ width: `${shareOfTotal(day)}%` }"></span>
              </span>
              <span class="text-right font-num text-[14px] text-accent-ink">
                {{ day.hitRate === null ? "—" : `${formatPercent(day.hitRate)}%` }}
              </span>
              <span class="text-right font-num text-[14px] font-medium">{{ formatUSD(day.cost) }}</span>
              <span class="text-center text-[11px] text-ink-2">{{ expandedDate === day.date ? "▲" : "▼" }}</span>
            </button>

            <div v-if="expandedDate === day.date" class="mx-3 mb-2 rounded-xl bg-well-2 px-3.5 py-3.5">
              <div class="grid grid-cols-4 gap-2.5">
                <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
                  <span class="text-[12px] text-ink-3">输入</span>
                  <span class="font-num text-[15px] font-medium">{{ formatCompact(day.input) }}</span>
                </span>
                <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
                  <span class="text-[12px] text-ink-3">输出</span>
                  <span class="font-num text-[15px] font-medium">{{ formatCompact(day.output) }}</span>
                </span>
                <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
                  <span class="text-[12px] text-ink-3">缓存读取</span>
                  <span class="font-num text-[15px] font-medium text-accent-ink">{{ formatCompact(day.cacheRead) }}</span>
                </span>
                <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
                  <span class="text-[12px] text-ink-3">缓存创建</span>
                  <span class="font-num text-[15px] font-medium">{{ formatCompact(day.cacheWrite) }}</span>
                </span>
              </div>
              <div class="mt-2.5 text-[13px] text-ink-2">
                有效轮次 {{ day.validTurnsTotal }} · 异常轮次 {{ day.invalidTurnsTotal }} · 合计 {{ formatCompact(day.total) }} token
              </div>
            </div>
          </div>

          <div v-if="tableRows.length === 0" class="px-[26px] py-10 text-center text-[13.5px] text-ink-3">
            这个时间段还没有记录
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-hairline bg-foot px-[26px] py-[11px] text-[13px] text-ink-3">
          <span>价格按公开档位估算，以 Provider 账单为准</span>
          <span class="xl:ml-auto">日期按 UTC 归档</span>
        </div>
      </div>
    </div>
  </div>
</template>
