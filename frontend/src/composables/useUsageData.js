// 用量面板的取数与派生层。原先整块长在 Usage.vue 里，随「用量下沉到 Cursor 页」
// 抽出来，让面板组件只管排版。口径没有任何变化：数据源仍是本机 usage.json。
import { appState, saveIncludeCacheWriteInHitRate, syncHomeMetrics } from "@/state/appState";
import {
  cacheHitRates,
  deriveTokens,
  estimateCost,
  estimateCostByModels,
  formatFull,
  formatPercent,
  formatUSD,
  splitCompact,
  sumDays,
  sumModels,
} from "@/state/usageMetrics";
import { computed, ref } from "vue";

export const RANGE_OPTIONS = [
  { label: "今天", value: "today" },
  { label: "近 7 天", value: "7d" },
  { label: "近 30 天", value: "30d" },
  { label: "全部", value: "all" },
];
export const CHART_MAX_DAYS = 14;

const RANGE_LENGTHS = { today: 1, "7d": 7, "30d": 30 };

function toNumberSafe(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}

// 把模型桶合并回「一天的计数」形状，筛选打开后 KPI / 图表都用它。
function countersFromModels(models) {
  const empty = {
    providerCalls: 0,
    turnsTotal: 0,
    validTurnsTotal: 0,
    invalidTurnsTotal: 0,
    cacheReadTokens: 0,
    cacheWriteTokens: 0,
    promptTokensTotal: 0,
    requestTokensTotal: 0,
  };
  return models.reduce((total, model) => ({
    ...total,
    providerCalls: total.providerCalls + toNumberSafe(model.providerCalls),
    cacheReadTokens: total.cacheReadTokens + toNumberSafe(model.cacheReadTokens),
    cacheWriteTokens: total.cacheWriteTokens + toNumberSafe(model.cacheWriteTokens),
    promptTokensTotal: total.promptTokensTotal + toNumberSafe(model.promptTokensTotal),
    requestTokensTotal: total.requestTokensTotal + toNumberSafe(model.requestTokensTotal),
  }), empty);
}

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

function deltaOf(current, previous, hasPrevious, unit = "%") {
  if (!hasPrevious || !Number.isFinite(previous) || previous <= 0) return null;
  const delta = ((current - previous) / previous) * 100;
  if (!Number.isFinite(delta)) return null;
  return { text: `${delta >= 0 ? "+" : "−"}${Math.abs(delta).toFixed(1)}${unit}`, up: delta >= 0 };
}

function tokenKpi(key, label, value, spark) {
  const split = splitCompact(value);
  return { key, label, value: split.value, unit: split.unit, delta: null, spark };
}

export function useUsageData() {
  const activeRange = ref("7d");
  const modelFilter = ref([]);
  const providerFilter = ref([]);
  const expandedDate = ref("");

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

  const rangeLength = computed(() => RANGE_LENGTHS[activeRange.value] ?? 0);
  const rangeLabel = computed(() => RANGE_OPTIONS.find((option) => option.value === activeRange.value)?.label || "");

  function daysWithin(endDate, length) {
    if (length <= 0) return days.value;
    const start = shiftDate(endDate, -(length - 1));
    return days.value.filter((day) => day.date >= start && day.date <= endDate);
  }

  const selectedDays = computed(() => daysWithin(utcToday(), rangeLength.value));
  const previousDays = computed(() =>
    (rangeLength.value <= 0 ? [] : daysWithin(shiftDate(utcToday(), -rangeLength.value), rangeLength.value)));

  // 「全部」用 usage.json 的总计，它比按日桶更权威（按日桶可能被裁剪过）。
  const currentTotals = computed(() => {
    if (filtersActive.value) return sumDays(selectedDays.value);
    return activeRange.value === "all" ? appState.homeMetrics : sumDays(selectedDays.value);
  });
  const currentTokens = computed(() => deriveTokens(currentTotals.value));
  const currentModels = computed(() => {
    if (activeRange.value === "all" && !filtersActive.value) return appState.homeMetrics.models || [];
    return sumModels(selectedDays.value);
  });

  // 明细按当前时间段与筛选过一遍；事件带时间戳，能直接按范围切。
  const currentEvents = computed(() => {
    const events = appState.homeMetrics.recentEvents || [];
    const start = rangeLength.value > 0 ? shiftDate(utcToday(), -(rangeLength.value - 1)) : "";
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

  const chartDays = computed(() =>
    (activeRange.value === "all" ? days.value.slice(-CHART_MAX_DAYS) : selectedDays.value));
  const chartTruncated = computed(() => activeRange.value === "all" && days.value.length > CHART_MAX_DAYS);
  const tableRows = computed(() => [...selectedDays.value].reverse());

  const updatedAtText = computed(() => {
    const raw = appState.homeMetrics.updatedAt;
    if (!raw) return "";
    const date = new Date(raw);
    if (Number.isNaN(date.getTime())) return "";
    return `${String(date.getHours()).padStart(2, "0")}:${String(date.getMinutes()).padStart(2, "0")}`;
  });

  function sparkValues(pick) {
    return days.value.slice(-7).map(pick);
  }

  const hitDelta = computed(() => {
    const previousHit = cacheHitRates(previousTokens.value).default;
    if (!previousDays.value.length || previousHit === null || currentHitRate.value === null) return null;
    const up = currentHitRate.value >= previousHit;
    return { text: `${up ? "+" : "−"}${Math.abs((currentHitRate.value - previousHit) * 100).toFixed(1)}pt`, up };
  });

  const kpis = computed(() => {
    const hasPrevious = previousDays.value.length > 0;
    const previousSum = sumDays(previousDays.value);
    const tokens = splitCompact(currentTokens.value.request);
    const calls = currentTotals.value.providerCalls ?? 0;
    return [
      { key: "calls", label: "请求数", value: formatFull(calls), unit: "", delta: deltaOf(calls, previousSum.providerCalls, hasPrevious), spark: sparkValues((day) => day.providerCalls) },
      { key: "turns", label: "对话轮次", value: filtersActive.value ? "—" : formatFull(currentTotals.value.turnsTotal), unit: "", delta: deltaOf(currentTotals.value.turnsTotal, previousSum.turnsTotal, hasPrevious), spark: sparkValues((day) => day.turnsTotal) },
      { key: "tokens", label: "Token 总量", value: tokens.value, unit: tokens.unit, delta: deltaOf(currentTokens.value.request, previousTokens.value.request, hasPrevious), spark: sparkValues((day) => day.total) },
      tokenKpi("input", "输入", currentTokens.value.input, sparkValues((day) => day.input)),
      tokenKpi("output", "输出", currentTokens.value.output, sparkValues((day) => day.output)),
      tokenKpi("cacheRead", "缓存读取", currentTokens.value.cacheRead, sparkValues((day) => day.cacheRead)),
      { key: "cost", label: "估算成本", value: formatUSD(cost.value.total), unit: "", delta: deltaOf(cost.value.total, previousCost.value.total, hasPrevious), spark: sparkValues((day) => day.cost) },
      { key: "hit", label: "缓存命中率", value: formatPercent(currentHitRate.value), unit: "%", delta: hitDelta.value, spark: sparkValues((day) => (day.hitRate || 0) * 100), progress: currentHitRate.value },
    ];
  });

  function shareOfTotal(day) {
    const total = selectedDays.value.reduce((sum, item) => sum + item.total, 0);
    return total > 0 ? Math.round((day.total / total) * 100) : 0;
  }

  function toggleRow(date) {
    expandedDate.value = expandedDate.value === date ? "" : date;
  }

  async function refresh() {
    await syncHomeMetrics().catch(() => {});
  }

  function toggleCacheScope(value) {
    return saveIncludeCacheWriteInHitRate(value);
  }

  return {
    activeRange, modelFilter, providerFilter, expandedDate,
    filtersActive, modelOptions, providerOptions,
    days, selectedDays, currentTokens, currentModels, currentEvents,
    currentHitRate, altHitRate, includeCacheWrite, cost,
    chartDays, chartTruncated, tableRows, rangeLabel, updatedAtText, kpis,
    shareOfTotal, toggleRow, refresh, toggleCacheScope,
  };
}
