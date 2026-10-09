// 用量页「预估费用」卡片的视图模型:金额 = 内置价精确 + 社区价近似(两者都已计入 knownCostMicroUsd,
// approximate* 是其中按社区价定出的子集,只在快照价口径下由后端统计),仍有未定价调用时金额前加「≥」作下限。
// 口径限制:pricingMode=current 时后端不带价格来源,approximate* 恒为 0,本卡片会显示为精确值;
// 界面没有切到 current 的入口(usageCostView.test.mjs 钉住),新增入口前先给 current 口径补上来源。
// 分支只看数值与状态码,中文文案最后一步才取:打包后中文字面量是 i18n 对象,拿来比较在应用里不成立。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载。
import { formatMoney } from "./usageFormat.js";

export const COST_STATES = Object.freeze({
  exact: "exact",
  approximate: "approximate",
  partial: "partial",
  unpriced: "unpriced",
});

const COST_KPI_KEY = "estimated_cost_micro_usd";
const MICRO_USD_PER_USD = 1e6;
const COUNT_FORMAT = new Intl.NumberFormat("en-US");
const NOTE_PARTIAL = "部分自定义或未知模型尚未配置价格；当前金额只统计已定价调用，是完整费用的下限。";
const NOTE_APPROXIMATE = "内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。";
const NOTE_PARTIAL_APPROXIMATE =
  "部分模型还没有价格，当前金额是完整费用的下限；内置价格表不认识的模型按 LiteLLM 社区价格表估算，与实际账单可能有出入。";
const COMPLETION_MESSAGES = {
  [COST_STATES.exact]: "统计完成，数字已是精确值；之后每次启动只增量扫描变化的文件。",
  [COST_STATES.approximate]: "统计完成；部分费用按社区价估算，标为近似。之后每次启动只增量扫描变化的文件。",
  [COST_STATES.partial]: "扫描结果已刷新；未定价模型继续以费用下限标注。",
  [COST_STATES.unpriced]: "扫描结果已刷新；还没有价格的模型费用显示为「—」。",
};

function wholeCount(value) {
  const number = Number(value);
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : 0;
}

function money(microUsd) {
  return formatMoney(microUsd / MICRO_USD_PER_USD);
}

function coverageOf(pricing) {
  const coverage = pricing?.priceCoverage || {};
  const priced = wholeCount(coverage.pricedAttempts);
  const total = wholeCount(coverage.totalAttempts);
  return {
    known: Number(pricing?.knownCostMicroUsd),
    total,
    priced,
    unpriced: Math.max(0, total - priced),
    approximateAttempts: wholeCount(coverage.approximateAttempts),
    approximateCost: wholeCount(coverage.approximateCostMicroUsd),
  };
}

// 明细逐段返回,模板逐段渲染:拼成一个字符串会在切换语言时冻结译文。
function costDetails(coverage) {
  const details = [];
  if (coverage.approximateAttempts > 0) details.push(`其中 ${money(coverage.approximateCost)} 按社区价估算`);
  if (coverage.unpriced > 0) details.push(`未定价 ${COUNT_FORMAT.format(coverage.unpriced)} 次`);
  return details;
}

function plainView(state) {
  return { state, value: "", details: [], detailTone: "", note: "" };
}

// 一次都没定价或区间为空时不给下限:显示 $0.00 会被读成「没花钱」。
// 区间里一次调用都没有时后端同样给 known=false,但谈不上「有模型没价格」:不给状态码,
// 完成横幅沿用默认文案,不说出「还没有价格的模型」。
function partialView(coverage) {
  if (coverage.total <= 0) return plainView("");
  if (!Number.isFinite(coverage.known) || coverage.known < 0 || coverage.priced <= 0 || coverage.unpriced <= 0) {
    return plainView(COST_STATES.unpriced);
  }
  return {
    state: COST_STATES.partial,
    value: `≥${money(coverage.known)}`,
    details: costDetails(coverage),
    detailTone: "text-warn-ink",
    note: coverage.approximateAttempts > 0 ? NOTE_PARTIAL_APPROXIMATE : NOTE_PARTIAL,
  };
}

// costCardView:费用 KPI 的覆盖说明;value 为空串时沿用普通 KPI 文本(精确值或「—」)。
export function costCardView(kpi, pricing) {
  if (!kpi) return null;
  const coverage = coverageOf(pricing);
  if (kpi.known === false) return partialView(coverage);
  if (coverage.approximateAttempts <= 0) return plainView(COST_STATES.exact);
  return {
    state: COST_STATES.approximate,
    value: "",
    details: costDetails(coverage),
    detailTone: "text-cost-ink",
    note: NOTE_APPROXIMATE,
  };
}

// kpiCostFields:localKpiRows 每格都带的费用字段;非费用格传 null,得到全空的字段。
export function kpiCostFields(view) {
  return { costState: view?.state || "", details: view?.details || [], detailTone: view?.detailTone || "", note: view?.note || "" };
}

export function kpiCostState(rows) {
  for (const row of Array.isArray(rows) ? rows : []) {
    const cost = (Array.isArray(row) ? row : []).find((kpi) => kpi?.key === COST_KPI_KEY);
    if (cost) return cost.costState || "";
  }
  return "";
}

// 扫描完成横幅的说明:含近似费用时不能再说「数字已是精确值」。
export function scanCompletionMessage(costState) {
  return COMPLETION_MESSAGES[costState] || COMPLETION_MESSAGES[COST_STATES.exact];
}
