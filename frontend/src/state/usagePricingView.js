import dayjs from "dayjs";

// 设置 › 用量 › 价格里社区价那部分的展示文案与清单规整。数据形状对应 Go 侧
// usage.PricingSettingsView 的 communityTable / unknownModels / communityModels / priceMismatches。
// 分支只看原因码与数值,中文文案最后一步才取(打包后是 i18n 对象,不能拿来比较)。

const SHA_PREFIX_LENGTH = 12;
const DATE_TIME_FORMAT = "YYYY-MM-DD HH:mm";
const SEPARATOR = " · ";
const COUNT_FORMAT = new Intl.NumberFormat("en-US");
// 与 Go 侧 pricing.UnknownReasonNoPublicPrice / UnknownReasonOther 一一对应(usagePricingView.test.mjs 从 Go 源码核对)。
const REASON_NO_PUBLIC_PRICE = "no_public_price";
const REASON_OTHER = "other";
// 单位 USD/MTok,与 usage.PriceRates 字段一一对应;tool 按次计价,对照里不列。
const RATE_FIELDS = [
  ["input", "输入"],
  ["cacheRead", "缓存读"],
  ["cacheWrite", "缓存写"],
  ["cacheWrite5m", "5 分钟缓存写"],
  ["cacheWrite1h", "1 小时缓存写"],
  ["output", "输出"],
];

export const COMMUNITY_AUTO_UPDATE_NOTE =
  "每天最多一次，失败后每小时最多重试一次，从 raw.githubusercontent.com 下载 LiteLLM 社区价格表，是不带应用版本与设备信息的普通下载请求，遵循出站代理设置；关闭后只用已下载或随应用附带的副本。「立即更新」不受这个开关限制。";
export const UNKNOWN_MODELS_NOTE = "这些模型在内置价格表和社区价格表里都查不到价格，不计入费用合计，合计显示为下限。";
export const COMMUNITY_MODELS_NOTE = "这些模型不在内置价格表里，费用按 LiteLLM 社区价格表估算，标为近似。";
export const PRICE_MISMATCH_NOTE = "只用来发现内置价格表是否过时，不影响计价。单位：美元 / 百万 token。";

function text(value) {
  return typeof value === "string" ? value.trim() : "";
}

function list(value) {
  return Array.isArray(value) ? value : [];
}

function wholeCount(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : 0;
}

// 在用随应用附带的副本时后端不给 fetchedAt;零值时间同样当作「从未下载」。
function timestamp(value) {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}

function callsText(count) {
  return count > 0 ? `${COUNT_FORMAT.format(count)} 次调用` : "";
}

export function communityTableText(table) {
  const sha = text(table?.sha256).slice(0, SHA_PREFIX_LENGTH);
  if (!sha) return "还没有读到社区价格表";
  const fetched = timestamp(table.fetchedAt);
  return [
    `版本 ${sha}`,
    `${wholeCount(table.entries)} 个模型`,
    fetched ? `上次成功更新 ${dayjs(fetched).format(DATE_TIME_FORMAT)}` : "尚未下载，使用随应用附带的副本",
  ].join(SEPARATOR);
}

// 只读 updated:后端 usage.CommunityPriceUpdateResult 的其余字段不影响文案。
export function communityUpdateResultText(result) {
  if (!result) return "";
  return result.updated ? "社区价格表已更新；未定价和按社区价估算的调用会在后台重算。" : "社区价格表已是最新";
}

// 按调用次数从多到少;key 带序号,同一模型在不同计费面各出现一次也不撞 key。
function modelRows(items) {
  return list(items)
    .filter((item) => text(item?.model))
    .map((item) => ({ item, model: text(item.model), count: wholeCount(item.count) }))
    .sort((left, right) => right.count - left.count || left.model.localeCompare(right.model))
    .map((row, index) => ({ ...row, key: `${text(row.item.provider)}:${row.model}:${index}` }));
}

function reasonText(reason) {
  const code = text(reason);
  if (!code) return "";
  if (code === REASON_NO_PUBLIC_PRICE) return "无公开 API 价格";
  if (code === REASON_OTHER) return "其他";
  return `其他：${code}`;
}

export function unknownModelRows(models) {
  return modelRows(models).map(({ item, key, model, count }) => ({
    key,
    model,
    countText: callsText(count),
    reasonText: reasonText(item.reason),
  }));
}

export function communityModelRows(models) {
  return modelRows(models).map(({ key, model, count }) => ({ key, model, countText: callsText(count) }));
}

export function rateSummary(rates) {
  return RATE_FIELDS.filter(([field]) => text(rates?.[field]))
    .map(([field, label]) => `${label} $${text(rates[field])}`)
    .join(SEPARATOR);
}

export function priceMismatchRows(items) {
  return list(items)
    .filter((item) => text(item?.model))
    .map((item, index) => ({
      key: `${text(item.provider)}:${text(item.model)}:${index}`,
      model: text(item.model),
      catalogText: `内置：${rateSummary(item.catalogRates)}`,
      communityText: `社区：${rateSummary(item.communityRates)}`,
    }));
}
