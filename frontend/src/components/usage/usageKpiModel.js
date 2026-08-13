// 相对路径而非 @ 别名：本模块被 node --test 直接加载，别名只在 vite 里解析。
import { formatDuration, formatMoney, formatTokens } from "../../state/usageFormat.js";

// 三组卡片的 key 顺序是布局契约：每组恒为 5 张，缺指标降级成占位，
// 保证切换分组时网格不跳动。key 名对应 internal/usage/store/dashboard.go 的投影。
const PRIMARY_KEYS = ["estimated_cost_micro_usd", "tokens", "input_tokens", "output_tokens", "cache_tokens"];
const ACTIVITY_KEYS = ["active_seconds", "total_seconds", "sessions", "total_messages", "user_messages"];
const REQUEST_KEYS = ["requests", "attempts", "errors", "retries", "p95_latency_millis"];

const LABELS = {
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
  requests: "逻辑请求",
  attempts: "网络尝试",
  errors: "错误",
  retries: "重试",
  p95_latency_millis: "P95 延迟",
};

const TONES = { estimated_cost_micro_usd: "cost", active_seconds: "time" };

export function kpiGroups(kpis) {
  const byKey = indexKpis(kpis);
  return {
    primary: PRIMARY_KEYS.map((key) => card(key, byKey[key])),
    activity: ACTIVITY_KEYS.map((key) => card(key, byKey[key])),
    request: REQUEST_KEYS.map((key) => card(key, byKey[key])),
  };
}

function indexKpis(kpis) {
  const result = Object.create(null);
  for (const kpi of Array.isArray(kpis) ? kpis : []) {
    if (kpi && typeof kpi === "object" && typeof kpi.key === "string") result[kpi.key] = kpi;
  }
  return result;
}

function card(key, kpi) {
  return {
    key,
    label: LABELS[key] || key,
    value: formatValue(key, kpi),
    delta: formatDelta(kpi),
    tone: TONES[key] || "plain",
  };
}

function formatValue(key, kpi) {
  if (!kpi || kpi.known === false) return "—";
  const number = Number(kpi.value);
  if (!Number.isFinite(number)) return "—";
  if (key === "estimated_cost_micro_usd") return formatMoney(number / 1_000_000);
  if (key.endsWith("_tokens") || key === "tokens") return formatTokens(number);
  if (key.endsWith("_seconds")) return formatDuration(number);
  if (key === "p95_latency_millis") return `${Math.round(number)}ms`;
  return new Intl.NumberFormat("en-US").format(Math.round(number));
}

function formatDelta(kpi) {
  const value = Number(kpi?.delta);
  if (!Number.isFinite(value)) return "";
  return `${value > 0 ? "+" : ""}${(value * 100).toFixed(1)}%`;
}

export function deltaTone(delta) {
  if (typeof delta !== "string" || delta === "") return "";
  return delta.startsWith("-") ? "down" : "up";
}
