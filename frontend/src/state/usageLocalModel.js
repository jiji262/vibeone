// 本机用量页(/usage)的纯视图模型:把 dashboard 载荷折成趋势柱/热力格/环形段/
// 记录行。不碰 DOM 与 Vue,node --test 直接可测。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载,别名只在 vite 里解析。
import { donutArcs } from "./usageChartHover.js";
import { formatDuration, formatMoney, formatTokens } from "./usageFormat.js";
// 与 usageMetrics.MODEL_SEGMENT_COLORS 同值;不 import 它——那个模块经 "@/utils"
// 别名引依赖,node --test 解析不了。两处都是 CSS 变量名,漂移会被样式审查发现。
// 用 series-* 序数梯度而不是角色色:角色色一色一义,紫已经表示「输出 token」,
// 不能在同一屏里又表示「第三个模型」。
const SEGMENT_COLORS = [
  "rgb(var(--atr-series-1))",
  "rgb(var(--atr-series-2))",
  "rgb(var(--atr-series-3))",
  "rgb(var(--atr-series-4))",
  "rgb(var(--atr-series-5))",
  "rgb(var(--atr-series-6))",
];
const SEGMENT_REST = "rgb(var(--atr-ink-4))";

export const LOCAL_METRICS = [
  ["token", "Token"],
  ["cost", "费用"],
  ["duration", "时长"],
];

const WEEKLY_THRESHOLD_DAYS = 45;
const WEEKDAY_LABELS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

function positive(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : 0;
}

function tokenParts(kpis) {
  const tokens = kpis?.tokenUsage || {};
  return {
    output: positive(tokens.outputNonReasoning) + positive(tokens.outputReasoning),
    input: positive(tokens.inputNonCached),
    cache: positive(tokens.inputCacheRead) + positive(tokens.inputCacheWrite) +
      positive(tokens.inputCacheWrite5m) + positive(tokens.inputCacheWrite1h) +
      positive(tokens.inputCacheWriteUnknown),
  };
}

function metricAmount(kpis, cost, metric) {
  if (metric === "cost") return positive(cost) / 1e6;
  if (metric === "duration") return positive(kpis?.activeSeconds);
  const parts = tokenParts(kpis);
  return parts.output + parts.input + parts.cache;
}

export function formatMetric(metric, value) {
  if (metric === "cost") return formatMoney(value);
  if (metric === "duration") return formatDuration(value);
  return formatTokens(value);
}

// ---- KPI ---------------------------------------------------------------

const KPI_ROWS = [
  ["estimated_cost_micro_usd", "tokens", "input_tokens", "output_tokens", "cache_tokens"],
  ["active_seconds", "total_seconds", "sessions", "total_messages", "user_messages"],
];
const KPI_LABELS = {
  estimated_cost_micro_usd: "预估费用",
  tokens: "总 Token",
  input_tokens: "输入 Token",
  output_tokens: "输出 Token",
  cache_tokens: "缓存 Token",
  active_seconds: "活跃时长",
  total_seconds: "总时长",
  sessions: "会话数",
  total_messages: "总消息数",
  user_messages: "用户消息数",
};
// 一色一义:费用走 cost、缓存走 cache;活跃时长没有角色色,用正文色(accent/info 不兼职)。
const KPI_TONES = {
  estimated_cost_micro_usd: "text-cost-ink",
  active_seconds: "text-ink",
  cache_tokens: "text-cache-ink",
};

function kpiText(key, kpi) {
  if (!kpi || kpi.known === false) return "—";
  const value = Number(kpi.value);
  if (!Number.isFinite(value)) return "—";
  if (key === "estimated_cost_micro_usd") return formatMoney(value / 1e6);
  if (key.endsWith("_seconds")) return formatDuration(value);
  if (key.endsWith("tokens") || key === "tokens") return formatTokens(value);
  return new Intl.NumberFormat("en-US").format(Math.round(value));
}

function partialCostView(kpi, pricing) {
  if (!kpi || kpi.known !== false) return null;
  const known = Number(pricing?.knownCostMicroUsd);
  const priced = Number(pricing?.priceCoverage?.pricedAttempts);
  const total = Number(pricing?.priceCoverage?.totalAttempts);
  if (![known, priced, total].every(Number.isFinite) || known < 0 || priced <= 0 || priced >= total) return null;
  const number = new Intl.NumberFormat("en-US");
  return {
    value: `≥${formatMoney(known / 1e6)}`,
    partial: true,
    detail: `已定价 ${number.format(priced)} / ${number.format(total)} 次调用`,
    note: "部分自定义或未知模型尚未配置价格；当前金额只统计已定价调用，是完整费用的下限。",
  };
}

export function localKpiRows(kpis, pricing = {}) {
  const byKey = Object.create(null);
  for (const kpi of Array.isArray(kpis) ? kpis : []) {
    if (kpi && typeof kpi.key === "string") byKey[kpi.key] = kpi;
  }
  return KPI_ROWS.map((row) => row.map((key) => {
    const partial = key === "estimated_cost_micro_usd" ? partialCostView(byKey[key], pricing) : null;
    return {
      key,
      label: KPI_LABELS[key],
      value: partial?.value || kpiText(key, byKey[key]),
      tone: KPI_TONES[key] || "text-ink",
      partial: partial?.partial || false,
      detail: partial?.detail || "",
      note: partial?.note || "",
    };
  }));
}

// ---- 趋势(自适应日/周) ------------------------------------------------

function localDayKey(iso, timezone) {
  return new Intl.DateTimeFormat("en-CA", { timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit" })
    .format(new Date(iso));
}

function shortLabel(dayKey) {
  const [, month, day] = dayKey.split("-");
  return `${Number(month)}/${Number(day)}`;
}

// 与 vibecafe 一致:≤45 天按日出柱(标签 8/9),更长按周聚合(标签 5/17-5/23),
// 标题跟着粒度变。周从周日起,与分时活跃的行序一致。
export function localTrendModel(dailyBuckets, metric = "token", timezone = "UTC") {
  const days = (Array.isArray(dailyBuckets) ? dailyBuckets : []).map((bucket) => ({
    key: localDayKey(bucket.startAt, timezone),
    date: new Date(bucket.startAt),
    kpis: bucket.kpis,
    cost: bucket.estimatedCostMicroUsd,
  }));
  const weekly = days.length > WEEKLY_THRESHOLD_DAYS;
  const groups = new Map();
  for (const day of days) {
    let label = shortLabel(day.key);
    let order = day.key;
    if (weekly) {
      const start = new Date(day.date);
      start.setUTCDate(start.getUTCDate() - start.getUTCDay());
      const end = new Date(start);
      end.setUTCDate(end.getUTCDate() + 6);
      const startKey = localDayKey(start.toISOString(), "UTC");
      label = `${shortLabel(startKey)}-${shortLabel(localDayKey(end.toISOString(), "UTC"))}`;
      order = startKey;
    }
    const group = groups.get(order) || { label, output: 0, input: 0, cache: 0, amount: 0, costMicroUsd: 0, costKnown: false, activeSeconds: 0 };
    const parts = tokenParts(day.kpis);
    group.output += parts.output;
    group.input += parts.input;
    group.cache += parts.cache;
    group.amount += metricAmount(day.kpis, day.cost, metric);
    if (positive(day.cost) > 0) {
      group.costMicroUsd += positive(day.cost);
      group.costKnown = true;
    }
    group.activeSeconds += positive(day.kpis?.activeSeconds);
    groups.set(order, group);
  }
  const bars = [...groups.entries()].sort(([left], [right]) => (left < right ? -1 : 1)).map(([, group]) => group);
  const max = Math.max(1, ...bars.map((bar) => (metric === "token" ? bar.output + bar.input + bar.cache : bar.amount)));
  return {
    title: weekly ? "每周趋势" : "每日趋势",
    weekly,
    max,
    bars: bars.map((bar) => ({
      label: bar.label,
      total: metric === "token" ? bar.output + bar.input + bar.cache : bar.amount,
      detail: trendBarDetail(bar),
      // token 档三段堆叠,沿用 Atrium 既有语义:输出=info 蓝、输入=chartIn、缓存=accent 绿。
      segments: metric === "token"
        ? [
          { name: "输出", cls: "bg-chartOut", value: bar.output },
          { name: "输入", cls: "bg-chartIn", value: bar.input },
          { name: "缓存", cls: "bg-chartCache", value: bar.cache },
        ]
        : [{ name: LOCAL_METRICS.find(([key]) => key === metric)?.[1] || metric, cls: "bg-cost", value: bar.amount }],
    })),
  };
}

// hover 明细与 vibecafe 同款:总 Token + 三段拆分 + 费用(绿色)。整数用千分位
// 全量数字,不用 K/M 缩写——明细的意义就是给精确值。时长仅在有活跃时间时追加。
function fullNumber(value) {
  return new Intl.NumberFormat("en-US").format(Math.round(value));
}

function trendBarDetail(bar) {
  const rows = [
    { label: "总 Token", value: fullNumber(bar.output + bar.input + bar.cache) },
    { label: "输入", value: fullNumber(bar.input) },
    { label: "输出", value: fullNumber(bar.output) },
    { label: "缓存", value: fullNumber(bar.cache) },
  ];
  if (bar.activeSeconds > 0) rows.push({ label: "活跃", value: formatDuration(bar.activeSeconds) });
  if (bar.costKnown) rows.push({ label: "费用", value: formatMoney(bar.costMicroUsd / 1e6), tone: "cost" });
  return rows;
}

// ---- 分时活跃热力 -------------------------------------------------------

function weekdayIndex(iso, timezone) {
  const name = new Intl.DateTimeFormat("en-US", { timeZone: timezone, weekday: "short" }).format(new Date(iso));
  return ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"].indexOf(name);
}

// 7×24 网格;强度分 6 级(0=空),级差按最大值线性切,签名元素用 accent 透明度渐变。
export function localHeatmapModel(cells, metric = "token", timezone = "UTC") {
  const grid = Array.from({ length: 7 }, () => Array.from({ length: 24 }, () => 0));
  for (const cell of Array.isArray(cells) ? cells : []) {
    const day = weekdayIndex(cell.startAt, timezone);
    const hour = Number(cell.hour);
    if (day < 0 || !Number.isInteger(hour) || hour < 0 || hour > 23) continue;
    grid[day][hour] += metricAmount(cell.kpis, cell.estimatedCostMicroUsd, metric);
  }
  const flat = grid.flat();
  const max = Math.max(...flat);
  const total = flat.reduce((sum, value) => sum + value, 0);
  return {
    max,
    total,
    metricLabel: LOCAL_METRICS.find(([key]) => key === metric)?.[1] || metric,
    rows: grid.map((hours, day) => ({
      label: WEEKDAY_LABELS[day],
      cells: hours.map((value, hour) => heatmapCell(day, hour, value, { max, total, metric })),
    })),
  };
}

// 每格的 hover 明细:时段(周几 + 起止整点)、当前口径数值、占全范围比例。
// 空格也给完整文案——「这个时段没在用」本身就是信息,浮层不该在空格上消失。
function heatmapCell(day, hour, value, { max, total, metric }) {
  const from = String(hour).padStart(2, "0");
  const to = String((hour + 1) % 24).padStart(2, "0");
  return {
    hour,
    value,
    level: max <= 0 || value <= 0 ? 0 : Math.min(5, 1 + Math.floor((value / max) * 5)),
    label: `${WEEKDAY_LABELS[day]} ${from}:00-${to}:00`,
    valueText: value > 0 ? formatMetric(metric, value) : "无用量",
    shareText: total > 0 ? `${((value / total) * 100).toFixed(1)}%` : "0%",
  };
}

// ---- 维度分布环形 -------------------------------------------------------

export const LOCAL_DIMENSIONS = [
  { dimension: "tool", title: "工具分布", icon: "icon-[mdi--console-line]" },
  { dimension: "model", title: "模型分布", icon: "icon-[mdi--brain]" },
  { dimension: "project", title: "项目分布", icon: "icon-[mdi--folder-text-outline]" },
  { dimension: "terminal", title: "终端分布", icon: "icon-[mdi--monitor]" },
];
const DONUT_TOP = 6;

export function localDonutModel(rankings, dimension, metric = "token") {
  const rows = (Array.isArray(rankings) ? rankings : [])
    .filter((ranking) => ranking?.dimension === dimension)
    .map((ranking) => ({
      key: ranking.key,
      value: metric === "cost"
        ? positive(ranking.estimatedCostMicroUsd) / 1e6
        : metricAmount(ranking.kpis, ranking.estimatedCostMicroUsd, "token"),
    }))
    .filter((row) => row.value > 0)
    .sort((left, right) => right.value - left.value);
  const top = rows.slice(0, DONUT_TOP);
  const rest = rows.slice(DONUT_TOP).reduce((total, row) => total + row.value, 0);
  const segments = top.map((row, index) => ({ ...row, color: SEGMENT_COLORS[index % SEGMENT_COLORS.length] }));
  if (rest > 0) segments.push({ key: "其他", value: rest, color: SEGMENT_REST });
  const total = segments.reduce((sum, segment) => sum + segment.value, 0);
  return {
    total,
    totalText: formatMetric(metric, total),
    // 弧长参数由 donutArcs 给:每段一条 SVG 圆弧,才能逐扇区 hover。
    segments: donutArcs(segments.map((segment) => ({
      ...segment,
      valueText: formatMetric(metric, segment.value),
      shareText: total > 0 ? `${((segment.value / total) * 100).toFixed(1)}%` : "0%",
    }))),
  };
}

// ---- 详细记录 -----------------------------------------------------------

export function localRecordRows(items) {
  return (Array.isArray(items) ? items : []).map((item) => ({
    ...item,
    dateText: item.date ? `${Number(item.date.slice(5, 7))}月${Number(item.date.slice(8, 10))}日` : "—",
    inputText: formatTokens(item.inputTokens),
    outputText: formatTokens(item.outputTokens),
    cacheText: item.cacheTokens > 0 ? formatTokens(item.cacheTokens) : "—",
    costText: item.estimatedCostMicroUsd == null ? "—" : formatMoney(item.estimatedCostMicroUsd / 1e6),
  }));
}

export function recordsPagerText(offset, count, total) {
  if (!total) return "暂无记录";
  return `显示 ${offset + 1}-${offset + count} 条, 共 ${total} 条`;
}
