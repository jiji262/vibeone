import { isPublicModelName } from "./annualPublicNames.js";

// 年度回顾的模型名与价格。回顾会发给别人看,所以模型名只显示公开的:价格表里有,或者认得出是公开模型的名字。
// 自建渠道起的名字、内部代号一律认作「没有公开名字」,由调用方归进其他。

const ROUTE_PREFIXES = ["chatgpt/", "openai/", "anthropic/"];
const DATE_PART = /[-@]20\d{2}-?\d{2}-?\d{2}(?=-|$)/;
const DEFAULT_ROUTE = { billingSurface: "api", region: "global", tier: "default" };
// Cursor 的历史只记缓存写入合计,不分时长;按时长计价的模型取默认的 5 分钟档。
const RATE_OF = {
  input: (rates) => rates.input,
  cacheRead: (rates) => rates.cacheRead,
  cacheWrite: (rates) => rates.cacheWrite ?? rates.cacheWrite5m,
  output: (rates) => rates.output,
};

const list = (value) => (Array.isArray(value) ? value : []);

// modelKey 去掉一层路由前缀与发布日期;前缀规则与后端 pricing.NormalizeModelID 一致。
function modelKey(name) {
  const text = String(name ?? "").trim();
  const prefix = ROUTE_PREFIXES.find((item) => text.startsWith(item)) ?? "";
  return text.slice(prefix.length).trim().toLowerCase().replace(DATE_PART, "");
}

// bareName 再去掉整段路径前缀:它可能是渠道名,不能显示。
const bareName = (name) => modelKey(name).split("/").pop();

function onDefaultRoute(entry) {
  return Object.entries(DEFAULT_ROUTE).every(([field, value]) => (entry[field] || value) === value);
}

// 同一个模型对上两条价格时记成 null:分不清该用哪条,宁可不计费。
function rateTable(currentPrices) {
  const table = new Map();
  for (const entry of currentPrices.filter(onDefaultRoute)) {
    const key = modelKey(entry.model);
    table.set(key, table.has(key) ? null : entry.rates);
  }
  return table;
}

// createModelCatalog 用设置里的价格视图建索引。
// publicName(名字) 返回可以公开的名字,没有就是空串;rates(名字) 返回今天的官方价,没有就是 null。
export function createModelCatalog(pricing) {
  const currentPrices = list(pricing?.currentPrices);
  const names = new Set([...currentPrices, ...list(pricing?.officialModels), ...list(pricing?.communityModels)]
    .map((entry) => bareName(entry.model)).filter(Boolean));
  const table = rateTable(currentPrices);
  const aliases = new Map(Object.entries(pricing?.modelAliases ?? {}).map(([alias, target]) => [modelKey(alias), modelKey(target)]));
  return {
    publicName(name) {
      const bare = bareName(name);
      return names.has(bare) || isPublicModelName(bare) ? bare : "";
    },
    rates(name) {
      const key = modelKey(name);
      return table.get(table.has(key) ? key : aliases.get(key)) ?? null;
    },
  };
}

// costMicroUsd 按每百万 token 的美元价折算成微美元;有用量的分量缺单价时返回 null。
export function costMicroUsd(tokens, rates) {
  if (!rates) return null;
  let total = 0;
  for (const [part, rateOf] of Object.entries(RATE_OF)) {
    if (!tokens[part]) continue;
    const rate = Number(rateOf(rates) || Number.NaN);
    if (!Number.isFinite(rate)) return null;
    total += tokens[part] * rate;
  }
  return Math.round(total);
}
