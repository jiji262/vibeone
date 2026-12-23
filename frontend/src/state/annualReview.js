import { costMicroUsd, createModelCatalog } from "./annualModels.js";
import { assignTones } from "./annualTones.js";
import { deriveTokens } from "./usageMetrics.js";
import { OTHER_TONE } from "../utils/annualPoster/palette.js";

// 年度回顾的唯一视图模型:分享图、页面和存下的报告都只读它的返回值。
// 里面只有日期、数量、公开的模型名和固定的工具代号;渠道名、项目、路径一概不进来。

const MONTHS = 12;
const DAY_MS = 86_400_000;
const TOP_MODELS = 8;
const YEAR_RANGE = { min: 2000, max: 2100 };
const PARTS = ["input", "cacheRead", "cacheWrite", "output"];
const CURSOR_TOOL = "cursor";
const LEDGER_TOOLS = ["claude-code", "codex"];
const OTHER_TOOL = "other";

const list = (value) => (Array.isArray(value) ? value : []);

function emptyUsage() {
  return {
    tokens: 0, calls: 0,
    parts: { input: 0, cacheRead: 0, cacheWrite: 0, output: 0 },
    cost: { microUsd: 0, approximateMicroUsd: 0, pricedCalls: 0, totalCalls: 0 },
  };
}

function addUsage(target, item) {
  target.tokens += item.tokens;
  target.calls += item.calls;
  for (const part of PARTS) target.parts[part] += item.parts[part];
  for (const field of Object.keys(target.cost)) target.cost[field] += item.cost[field];
  return target;
}

const sumUsage = (items) => items.reduce(addUsage, emptyUsage());
const sumParts = (parts) => PARTS.reduce((sum, part) => sum + parts[part], 0);

function ledgerUsage(row) {
  const parts = Object.fromEntries(PARTS.map((part) => [part, Number(row.tokens?.[part]) || 0]));
  return {
    tokens: sumParts(parts), parts, calls: Number(row.calls) || 0,
    cost: {
      microUsd: row.cost?.knownMicroUsd || 0, approximateMicroUsd: row.cost?.approximateMicroUsd || 0,
      pricedCalls: row.cost?.pricedCalls || 0, totalCalls: row.cost?.totalCalls || 0,
    },
  };
}

// cursorUsage 折算一条 Cursor 用量;价格取今天的官方价,没有就只计 token。
function cursorUsage(parts, calls, rates) {
  const microUsd = costMicroUsd(parts, rates);
  const totalCalls = Math.max(1, calls);
  return {
    tokens: sumParts(parts), parts, calls,
    cost: { microUsd: microUsd ?? 0, approximateMicroUsd: 0, pricedCalls: microUsd === null ? 0 : totalCalls, totalCalls },
  };
}

function cursorParts(source) {
  const { input, cacheRead, cacheWrite, output } = deriveTokens(source);
  return { input, cacheRead, cacheWrite, output };
}

// cursorEntries 把一天拆成逐模型的用量;没有公开名字的先用原名,由 modelGroups 比大小。
// 早期记录没有模型,差额单独成一条、不带名字。
function cursorEntries(day, catalog) {
  const rest = { parts: cursorParts(day), calls: Number(day.providerCalls) || 0 };
  const entries = list(day.models).map((model) => {
    const parts = cursorParts(model);
    const calls = Number(model.providerCalls) || 0;
    for (const part of PARTS) rest.parts[part] = Math.max(0, rest.parts[part] - parts[part]);
    rest.calls = Math.max(0, rest.calls - calls);
    return { name: catalog.publicName(model.model) || model.model, ...cursorUsage(parts, calls, catalog.rates(model.model)) };
  });
  entries.push({ name: "", ...cursorUsage(rest.parts, rest.calls, null) });
  return entries.filter((entry) => entry.tokens > 0).map((entry) => ({ ...entry, date: day.date }));
}

const monthOf = (date) => Number(date.slice(5, 7)) - 1;

function mergeDays(ledgerDays, cursor) {
  const days = new Map();
  const items = [...ledgerDays.map((day) => ({ date: day.date, ...ledgerUsage(day) })), ...cursor];
  for (const item of items) {
    if (!days.has(item.date)) days.set(item.date, { date: item.date, ...emptyUsage() });
    addUsage(days.get(item.date), item);
  }
  return [...days.values()].filter((day) => day.tokens > 0).sort((left, right) => (left.date < right.date ? -1 : 1));
}

function mergeMonths(days) {
  return Array.from({ length: MONTHS }, (_, month) => ({
    month, ...sumUsage(days.filter((day) => monthOf(day.date) === month)),
  }));
}

// groupBy 按名字合并若干行,每行带十二个月的 token 数;用得多的在前。
function groupBy(rows) {
  const groups = new Map();
  for (const { key, monthly, ...usage } of rows) {
    if (!groups.has(key)) groups.set(key, { key, monthly: Array(MONTHS).fill(0), ...emptyUsage() });
    const group = addUsage(groups.get(key), usage);
    monthly.forEach((value, month) => { group.monthly[month] += value; });
  }
  return [...groups.values()].filter((group) => group.tokens > 0).sort((left, right) => right.tokens - left.tokens);
}

const ledgerRows = (groups, keyOf) =>
  list(groups).map((group) => ({ key: keyOf(group.key), monthly: list(group.monthlyTokens), ...ledgerUsage(group) }));
const cursorRows = (entries, keyOf) => entries.map(({ date, name, ...usage }) => ({
  key: keyOf(name), monthly: Array.from({ length: MONTHS }, (_, month) => (month === monthOf(date) ? usage.tokens : 0)), ...usage,
}));

// modelGroups 每个模型一组;没有公开名字的用原名分组,只在这个模块里比大小,不进返回值。
const modelGroups = (summary, cursor, catalog) =>
  groupBy([...ledgerRows(summary.models, (key) => catalog.publicName(key) || key), ...cursorRows(cursor, (name) => name)]);

// 有颜色的模型一定单独列出来:模型表是颜色的图例。剩下的名额给用得最多的。
function mergeModels(groups, { publicName }, tones) {
  const named = groups.filter((group) => publicName(group.key));
  const colored = named.filter((group) => tones.ofModel(group.key) !== OTHER_TONE);
  const rest = named.filter((group) => !colored.includes(group)).slice(0, TOP_MODELS - colored.length);
  const others = groupBy(groups.filter((group) => !colored.includes(group) && !rest.includes(group)).map((group) => ({ ...group, key: "" })));
  const listed = [...colored, ...rest].sort((left, right) => right.tokens - left.tokens);
  return [...listed, ...others].map(({ key, ...group }) => ({ name: key, tone: tones.ofModel(key), ...group }));
}

function mergeTools(summary, cursor) {
  const toolOf = (key) => (LEDGER_TOOLS.includes(key) ? key : OTHER_TOOL);
  return groupBy([...ledgerRows(summary.tools, toolOf), ...cursorRows(cursor, () => CURSOR_TOOL)])
    .map(({ key, ...group }) => ({ id: key, ...group }));
}

function longestStreak(days) {
  let best = { days: 0, from: "", to: "" };
  let run = best;
  for (const { date } of days) {
    const follows = run.days > 0 && Date.parse(date) - Date.parse(run.to) === DAY_MS;
    run = follows ? { ...run, days: run.days + 1, to: date } : { days: 1, from: date, to: date };
    if (run.days > best.days) best = run;
  }
  return best;
}

function busiestDay(days) {
  return days.reduce((best, day) => (best && best.tokens >= day.tokens ? best : day), null);
}

// calendarEnd 是日历要画到的日子。Cursor 按 UTC 记日期,可能比本地的今天早到一天,以有记录的为准。
function calendarEnd(year, today, lastDate) {
  const yearEnd = `${year}-12-31`;
  const reached = today > lastDate ? today : lastDate;
  return reached < yearEnd ? reached : yearEnd;
}

// buildAnnualReview 合并账本汇总与 Cursor 历史。cursorDays 是 homeMetrics.daily,日期按 UTC 记;
// pricing 是用量设置里的价格视图,读不到时 Cursor 只计 token、不计费用;today 是本地日期 YYYY-MM-DD。
export function buildAnnualReview({ year, today, summary, cursorDays, pricing }) {
  const catalog = createModelCatalog(pricing);
  const cursor = list(cursorDays).filter((day) => day.date.startsWith(`${year}-`)).flatMap((day) => cursorEntries(day, catalog));
  const groups = modelGroups(summary ?? {}, cursor, catalog);
  const tones = assignTones(groups, catalog.publicName);
  const days = mergeDays(list(summary?.days), cursor.map(({ name: _name, ...entry }) => entry))
    .map((day) => ({ ...day, tone: tones.ofMonth(monthOf(day.date)) }));
  const hours = list(summary?.weekdayHours);
  const lastDate = days[days.length - 1]?.date ?? "";
  return {
    year, days,
    months: mergeMonths(days),
    models: mergeModels(groups, catalog, tones),
    // 用得最多的那个模型;它没有公开名字时是空串,这时不能说 models 里的第一个用得最多
    topModel: catalog.publicName(groups[0]?.key),
    tools: mergeTools(summary ?? {}, cursor),
    totals: sumUsage(days),
    firstDate: days[0]?.date ?? "",
    lastDate,
    until: calendarEnd(year, today, lastDate),
    streak: longestStreak(days),
    peak: busiestDay(days),
    hours: hours.some((row) => row.some((value) => value > 0)) ? hours : null,
    hasCursor: cursor.length > 0,
  };
}

// availableYears 返回有记录的年份,从新到旧。
export function availableYears(summary, cursorDays) {
  const years = new Set(list(cursorDays).filter((day) => deriveTokens(day).request > 0).map((day) => Number(day.date.slice(0, 4))));
  if (summary?.firstYear) {
    for (let year = summary.firstYear; year <= summary.lastYear; year += 1) years.add(year);
  }
  return [...years].filter((year) => year >= YEAR_RANGE.min && year <= YEAR_RANGE.max).sort((left, right) => right - left);
}

// defaultYear:一月里多半是想看刚过去的一年。
export function defaultYear(now) {
  return now.getMonth() === 0 ? now.getFullYear() - 1 : now.getFullYear();
}
