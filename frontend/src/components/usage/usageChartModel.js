// 相对路径而非 @ 别名：本模块被 node --test 直接加载，别名只在 vite 里解析。
import { formatDuration, formatMoney, formatTokens } from "../../state/usageFormat.js";

export const TREND_METRICS = [["token", "Token"], ["cost", "费用"], ["duration", "时长"]];

// token 视图堆叠三段，顺序与图例一致（输出在最上）。
const TOKEN_SEGMENTS = ["output", "input", "cache"];

export function trendSeries(buckets, metric = "token") {
  const items = Array.isArray(buckets) ? buckets.filter(hasStart) : [];
  if (!items.length) return [];
  const totals = items.map((bucket) => metricParts(bucket, metric));
  const max = Math.max(1, ...totals.map((parts) => sumValues(parts)));
  return items.map((bucket, index) => ({
    bucket,
    label: dayLabel(bucket),
    total: formatTotal(sumValues(totals[index]), metric),
    segments: segmentsFor(totals[index], max),
  }));
}

function hasStart(bucket) {
  return Boolean(bucket && (bucket.startAt || bucket.bucketStartUTC));
}

function metricParts(bucket, metric) {
  if (metric === "cost") return { cost: positive(bucket?.estimatedCostMicroUsd) };
  if (metric === "duration") return { duration: positive(bucket?.kpis?.activeSeconds) };
  const tokens = bucket?.kpis?.tokenUsage || {};
  return {
    output: positive(tokens.outputNonReasoning) + positive(tokens.outputReasoning),
    input: positive(tokens.inputNonCached),
    cache: positive(tokens.inputCacheRead) + positive(tokens.inputCacheWrite) +
      positive(tokens.inputCacheWrite5m) + positive(tokens.inputCacheWrite1h) +
      positive(tokens.inputCacheWriteUnknown),
  };
}

function segmentsFor(parts, max) {
  const keys = "cost" in parts ? ["cost"] : "duration" in parts ? ["duration"] : TOKEN_SEGMENTS;
  return keys.map((key) => ({ key, value: parts[key] || 0, height: ((parts[key] || 0) / max) * 100 }));
}

function sumValues(parts) {
  return Object.values(parts).reduce((total, value) => total + value, 0);
}

function positive(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? number : 0;
}

function formatTotal(value, metric) {
  if (metric === "cost") return formatMoney(value / 1_000_000);
  if (metric === "duration") return formatDuration(value);
  return formatTokens(value);
}

function dayLabel(bucket) {
  const time = new Date(bucket.startAt || bucket.bucketStartUTC);
  if (Number.isNaN(time.getTime())) return "";
  return `${time.getMonth() + 1}/${time.getDate()}`;
}

// 热力图 5 档灰阶：0 档留最浅底色，让空档位仍占格保持网格对齐。
const HEAT_STEPS = ["bg-surface-side", "bg-ink/10", "bg-ink/25", "bg-ink/45", "bg-ink/70", "bg-ink"];

export function heatStep(value, max) {
  const ratio = max > 0 ? value / max : 0;
  if (ratio <= 0) return HEAT_STEPS[0];
  const index = Math.min(HEAT_STEPS.length - 1, Math.ceil(ratio * (HEAT_STEPS.length - 1)));
  return HEAT_STEPS[index];
}

export const HEAT_LEGEND = HEAT_STEPS.slice(1);

export function heatValue(cell, metric = "token") {
  if (metric === "cost") return positive(cell?.estimatedCostMicroUsd);
  if (metric === "duration") return positive(cell?.kpis?.activeSeconds);
  const tokens = cell?.kpis?.tokenUsage || {};
  return sumValues({
    output: positive(tokens.outputNonReasoning) + positive(tokens.outputReasoning),
    input: positive(tokens.inputNonCached),
    cache: positive(tokens.inputCacheRead) + positive(tokens.inputCacheWrite) +
      positive(tokens.inputCacheWrite5m) + positive(tokens.inputCacheWrite1h) +
      positive(tokens.inputCacheWriteUnknown),
  });
}
