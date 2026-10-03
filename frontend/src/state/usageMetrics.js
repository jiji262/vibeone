import { mergeCacheMetrics } from "@/state/cacheMetrics";
import { formatCompactInteger, formatInteger } from "@/utils/numberFormat";

// 用量口径与估算的唯一实现：中继页与用量页共用，避免两处各算一套。
// 价格是各家公开档位（美元 / 百万 token），仅供参考。
export const TOKEN_PRICE_PER_MILLION = {
  input: 5,
  output: 25,
  cacheRead: 0.5,
  cacheWrite: 6.25,
};

// 按模型档位估算：没有模型归属的历史数据仍走上面的默认价（Opus 档），
// 有归属的按下表匹配，第一个命中的关键字生效。
const MODEL_PRICE_RULES = [
  { match: /opus/i, price: { input: 5, output: 25, cacheRead: 0.5, cacheWrite: 6.25 } },
  { match: /sonnet|fable/i, price: { input: 3, output: 15, cacheRead: 0.3, cacheWrite: 3.75 } },
  { match: /haiku/i, price: { input: 0.8, output: 4, cacheRead: 0.08, cacheWrite: 1 } },
  { match: /gpt-5.*(mini|nano)/i, price: { input: 0.25, output: 2, cacheRead: 0.025, cacheWrite: 0.25 } },
  { match: /gpt|o\d/i, price: { input: 1.25, output: 10, cacheRead: 0.125, cacheWrite: 1.25 } },
  { match: /deepseek|qwen|kimi|glm|free/i, price: { input: 0.3, output: 1.2, cacheRead: 0.03, cacheWrite: 0.3 } },
];

export function priceForModel(model) {
  const name = String(model || "").trim();
  if (!name) return TOKEN_PRICE_PER_MILLION;
  const hit = MODEL_PRICE_RULES.find((rule) => rule.match.test(name));
  return hit ? hit.price : TOKEN_PRICE_PER_MILLION;
}

export function toNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? Math.round(number) : 0;
}

// usage.json 只给 prompt 合计与请求合计，非缓存输入与输出都要反推出来。
export function deriveTokens(source) {
  const cacheRead = toNumber(source?.cacheReadTokens);
  const cacheWrite = toNumber(source?.cacheWriteTokens);
  const prompt = toNumber(source?.promptTokensTotal);
  const request = toNumber(source?.requestTokensTotal ?? source?.totalTokens);
  const input = Math.max(0, prompt - cacheRead - cacheWrite);
  return {
    input,
    output: Math.max(0, request - prompt),
    cacheRead,
    cacheWrite,
    prompt,
    request,
  };
}

export function rate(numerator, denominator) {
  const top = toNumber(numerator);
  const bottom = toNumber(denominator);
  return bottom > 0 ? top / bottom : null;
}

export function cacheHitRates(tokens) {
  return {
    default: rate(tokens.cacheRead, tokens.cacheRead + tokens.input),
    withWrite: rate(tokens.cacheRead, tokens.cacheRead + tokens.cacheWrite + tokens.input),
  };
}

export function estimateCost(tokens, model = "") {
  const rate = priceForModel(model);
  const price = (amount, perMillion) => (amount / 1_000_000) * perMillion;
  const input = price(tokens.input, rate.input);
  const output = price(tokens.output, rate.output);
  const cacheRead = price(tokens.cacheRead, rate.cacheRead);
  const cacheWrite = price(tokens.cacheWrite, rate.cacheWrite);
  return {
    input,
    output,
    cacheRead,
    cacheWrite,
    total: input + output + cacheRead + cacheWrite,
    // 缓存读取若按非缓存输入计价要多花的钱，就是缓存省下的部分。
    saved: price(tokens.cacheRead, rate.input - rate.cacheRead),
  };
}

// 把若干天的桶合并成一份累计口径，用量页的时间段切换直接用它。
export function sumDays(days) {
  const total = {
    providerCalls: 0,
    turnsTotal: 0,
    validTurnsTotal: 0,
    invalidTurnsTotal: 0,
    cacheReadTokens: 0,
    cacheWriteTokens: 0,
    promptTokensTotal: 0,
    requestTokensTotal: 0,
    cache: mergeCacheMetrics([]),
  };
  const cacheParts = [];
  for (const day of days || []) {
    total.providerCalls += toNumber(day.providerCalls);
    total.turnsTotal += toNumber(day.turnsTotal);
    total.validTurnsTotal += toNumber(day.validTurnsTotal);
    total.invalidTurnsTotal += toNumber(day.invalidTurnsTotal);
    total.cacheReadTokens += toNumber(day.cacheReadTokens);
    total.cacheWriteTokens += toNumber(day.cacheWriteTokens);
    total.promptTokensTotal += toNumber(day.promptTokensTotal);
    total.requestTokensTotal += toNumber(day.requestTokensTotal ?? day.totalTokens);
    cacheParts.push(day.cache);
  }
  total.cache = mergeCacheMetrics(cacheParts);
  return total;
}

export function formatUSD(value) {
  const amount = Number(value);
  if (!Number.isFinite(amount)) return "$0.00";
  if (amount > 0 && amount < 0.01) return "<$0.01";
  return `$${amount.toFixed(2)}`;
}

export function formatPercent(value, digits = 1) {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return "—";
  return `${(Math.max(0, Math.min(1, Number(value))) * 100).toFixed(digits)}`;
}

export function formatCompact(value) {
  return formatCompactInteger(value);
}

export function formatFull(value) {
  return formatInteger(value);
}

// 12,345,678 → { value: "12.3", unit: "M" }，配合等宽字体让数字位不跳动。
export function splitCompact(value) {
  const text = formatCompactInteger(value);
  const match = text.match(/^(-?[\d.,]+)([A-Z])?$/);
  return match ? { value: match[1], unit: match[2] || "" } : { value: text, unit: "" };
}

// 模型分布用的分类色板：全部取自界面既有 token，最多 6 段，其余并成「其他」。
// 环图分段用自己的序数梯度（绿三档 + 中性三档），刻意不借角色色：
// 角色色一色一义，紫在同一屏里已经表示「输出 token」，不能再兼职「第三个模型」。
export const MODEL_SEGMENT_COLORS = [
  "rgb(var(--atr-series-1))",
  "rgb(var(--atr-series-2))",
  "rgb(var(--atr-series-3))",
  "rgb(var(--atr-series-4))",
  "rgb(var(--atr-series-5))",
  "rgb(var(--atr-series-6))",
];
export const MODEL_SEGMENT_REST = "rgb(var(--atr-ink-4))";

// 把若干天的模型桶按模型名合并，用量页的时间段切换靠它。
export function sumModels(days) {
  const merged = new Map();
  for (const day of days || []) {
    for (const model of day.models || []) {
      const key = model.model;
      if (!key) continue;
      const current = merged.get(key) || {
        model: key,
        provider: model.provider,
        providerCalls: 0,
        inputTokens: 0,
        outputTokens: 0,
        cacheReadTokens: 0,
        cacheWriteTokens: 0,
        totalTokens: 0,
        promptTokensTotal: 0,
        requestTokensTotal: 0,
        cache: mergeCacheMetrics([]),
      };
      current.provider = current.provider || model.provider;
      current.providerCalls += toNumber(model.providerCalls);
      current.inputTokens += toNumber(model.inputTokens);
      current.outputTokens += toNumber(model.outputTokens);
      current.cacheReadTokens += toNumber(model.cacheReadTokens);
      current.cacheWriteTokens += toNumber(model.cacheWriteTokens);
      current.totalTokens += toNumber(model.totalTokens);
      current.promptTokensTotal += toNumber(model.promptTokensTotal);
      current.requestTokensTotal += toNumber(model.requestTokensTotal);
      current.cache = mergeCacheMetrics([current.cache, model.cache]);
      merged.set(key, current);
    }
  }
  return [...merged.values()].sort((left, right) => right.totalTokens - left.totalTokens);
}

// 有模型归属的部分按各自档位算，剩下的（历史数据）按默认档位算。
export function estimateCostByModels(models, fallbackTokens) {
  if (!models || models.length === 0) {
    return estimateCost(fallbackTokens);
  }
  const sum = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0, saved: 0 };
  for (const model of models) {
    const part = estimateCost(deriveTokens(model), model.model);
    sum.input += part.input;
    sum.output += part.output;
    sum.cacheRead += part.cacheRead;
    sum.cacheWrite += part.cacheWrite;
    sum.total += part.total;
    sum.saved += part.saved;
  }
  return sum;
}
