import { compactText, costText, dayText, joinSentences, monthTitle, percentText, tokenWord, weekdayTitle } from "./annualFormat.js";
import { punchCard } from "./annualCharts.js";
import { manyTones } from "./annualPoster.js";
import { monthlyBars } from "./annualSections.js";
import { OTHER_TONE } from "../utils/annualPoster/palette.js";

// 年度报告里的每一句话,按节分开,节的名字见 annualSections.js。标题就是那张图的结论,note 只补一句看图要知道的事,
// 空串表示没什么要补的。

// 页面标题下面和报告最后一节都用这一句,README 也照抄。读账本、存文件都只在本机;唯一的例外是临时链接里的长图,页面上另写一句。
export const DATA_STAYS_LOCAL = "年度回顾用到的所有数据都保存在本机，不会上传到服务器。";

const TOOL_NAMES = { "claude-code": "Claude Code", codex: "Codex", cursor: "Grok Build", other: "其他工具" };
const PART_NAMES = { cacheRead: "缓存读取", cacheWrite: "缓存写入", input: "新输入", output: "输出" };
const LEDGER_TOOLS = ["claude-code", "codex"];
// 连着三天以上才值得当标题。
const NOTABLE_STREAK = 3;

export const toolName = (id) => TOOL_NAMES[id] ?? TOOL_NAMES.other;
export const partName = (id) => PART_NAMES[id];

// 长图开头的图案没有说明,由正文第一句后面补上;PDF 的封面自己带着。
const FIGURE_CAPTIONS = {
  rings: { plain: "一圈是一天，越宽用得越多", colored: "一圈是一天，越宽用得越多，颜色是当月用得最多的模型" },
  feather: { plain: "一根羽枝是一天，越长用得越多", colored: "一根羽枝是一天，越长用得越多，颜色是当月用得最多的模型" },
};

function leadStory(review, { locale, figure, format }) {
  const caption = FIGURE_CAPTIONS[figure][manyTones(review) ? "colored" : "plain"];
  return { title: headLine(review, locale), note: format === "image" ? caption : "" };
}

function headLine({ days, firstDate, lastDate, totals }, locale) {
  const calls = totals.calls.toLocaleString(locale);
  if (days.length === 1) return `只有${dayText(firstDate, locale)}这一天，共 ${calls} 次模型调用。`;
  return `${dayText(firstDate, locale)}到${dayText(lastDate, locale)}，有 ${days.length} 天在用，共 ${calls} 次模型调用。`;
}

// 深色底上越用越亮,浅色底上越用越深。
const HOW_TO_READ = { day: "一格是一天，越深用得越多。", night: "一格是一天，越亮用得越多。" };

function monthsStory(review, { locale, theme, tokens }) {
  const top = review.months.reduce((best, month) => (month.tokens > best.tokens ? month : best));
  return {
    title: `${monthTitle(top.month, locale)}用得最多`,
    note: joinSentences([
      `${tokens(top.tokens)}，占全年的 ${percentText(top.tokens, review.totals.tokens, locale)}。`,
      HOW_TO_READ[theme],
      manyTones(review) && "颜色是当月用得最多的模型。",
    ], locale),
  };
}

function calendarStory({ days, streak, peak }, { locale, tokens }) {
  const busiest = `用得最多的一天是${dayText(peak.date, locale)}，${tokens(peak.tokens)}。`;
  if (streak.days < NOTABLE_STREAK) return { title: `有 ${days.length} 天在用`, note: busiest };
  return {
    title: `最长连续用了 ${streak.days} 天`,
    note: `${dayText(streak.from, locale)}到${dayText(streak.to, locale)}。${busiest}`,
  };
}

function hoursStory({ hours, hasCursor }, { locale }) {
  if (!hours) return null;
  const { busiestHour, busiestWeekday } = punchCard(hours);
  const weekday = weekdayTitle(busiestWeekday, locale);
  return {
    title: `${busiestHour}:00–${busiestHour + 1}:00 用得最多`,
    note: hasCursor
      ? `一周里${weekday}用得最多。圆越大，那个时段用得越多；Grok Build 不记录时段，没有算进来。`
      : `一周里${weekday}用得最多。圆越大，那个时段用得越多。`,
  };
}

function toolsStory(review, { locale, format }) {
  const { tools, totals } = review;
  const [top] = tools;
  return {
    title: tools.length === 1 ? `全部来自 ${toolName(top.id)}` : `${toolName(top.id)} 占 ${percentText(top.tokens, totals.tokens, locale)}`,
    note: monthlyBars(review, format) ? "十二根小柱子是一月到十二月，每一行按自己最高的那个月画。" : "",
  };
}

// 用得最多的模型可能没有公开名字,这时不能把表里排第一的说成用得最多。
function topModelTitle({ models, topModel }) {
  if (topModel) return `用得最多的模型是 ${topModel}`;
  const named = models.find((model) => model.name);
  return named ? `有公开名字的模型里，用得最多的是 ${named.name}` : "没有能公开显示名字的模型";
}

// legend 列出图上出现过的颜色各是哪个模型,从早到晚;只有一种颜色时不用解释,返回空表。
export function legend(review) {
  if (!manyTones(review)) return [];
  const used = new Set(review.days.map((day) => day.tone));
  const named = review.models.filter(({ tone }) => tone !== OTHER_TONE && used.has(tone)).sort((left, right) => left.tone - right.tone);
  return [...named.map(({ name, tone }) => ({ name, tone })), ...(used.has(OTHER_TONE) ? [{ name: "其余的模型", tone: OTHER_TONE }] : [])];
}

function partsStory({ totals }, { locale, showCost }) {
  const [id, tokens] = Object.entries(totals.parts).reduce((best, part) => (part[1] > best[1] ? part : best));
  return {
    title: `${percentText(tokens, totals.tokens, locale)} 是${partName(id)}`,
    note: showCost ? "缓存读取是模型重复读到的上下文，单价比新输入低得多。" : "缓存读取是模型重复读到的上下文。",
  };
}

function costNotes({ totals, tools }, { locale }) {
  const { microUsd, approximateMicroUsd, pricedCalls, totalCalls } = totals.cost;
  if (microUsd <= 0) return [pricedCalls < totalCalls && "用到的模型在价格表里查不到价格，没有算出费用。"];
  // 与总额同样取整,免得「其中」的一部分比总额还大;加号只跟在总额后面。
  const approximate = costText({ ...totals.cost, microUsd: approximateMicroUsd }).replace("+", "");
  return [
    "费用按各模型的公开价折算，不是实际账单。",
    tools.some(({ id, cost }) => id === "cursor" && cost.microUsd > 0) && "Grok Build 的用量按今天的公开价折算。",
    pricedCalls < totalCalls && `有 ${percentText(totalCalls - pricedCalls, totalCalls, locale)} 的调用没有价格，没算进费用，所以金额后面带加号。`,
    approximate && `其中 ${approximate} 按社区价格表估算。`,
  ];
}

const SQUARE_ROOT_SCALE = {
  rings: "日历的颜色按用量的平方根画，差得很多的日子也都看得清。",
  feather: "日历的颜色和羽枝的长短按用量的平方根画，差得很多的日子也都看得清。",
};

function sourceNotes({ days, tools, models, hasCursor }, { figure }) {
  return [
    tools.some(({ id }) => LEDGER_TOOLS.includes(id)) && "Claude Code、Codex 的数据来自这台电脑上的会话历史，日期按本机时区。",
    hasCursor && "Grok Build 的数据来自经过 VibeOne 的请求，日期按 UTC。",
    models.some(({ name }) => !name) && "「其他模型」包括没有公开名字的、用得较少的，以及没有记下名字的模型。",
    days.length > 1 && SQUARE_ROOT_SCALE[figure],
  ];
}

// annualStory 返回报告的全部文字。view 是 { locale, theme, figure, showCost, format };showCost 关掉后,一个字都不提费用。
export function annualStory(review, view) {
  const { locale, showCost } = view;
  const context = { ...view, tokens: (value) => `${compactText(value, locale)} ${tokenWord(locale)}` };
  return {
    lead: leadStory(review, context),
    months: monthsStory(review, context),
    calendar: calendarStory(review, context),
    hours: hoursStory(review, context),
    tools: toolsStory(review, context),
    models: { title: topModelTitle(review), note: "" },
    parts: partsStory(review, context),
    notes: { title: "关于这些数据", note: DATA_STAYS_LOCAL, items: [...(showCost ? costNotes(review, context) : []), ...sourceNotes(review, context)].filter(Boolean) },
  };
}
