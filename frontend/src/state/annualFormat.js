// 年度回顾的数字、金额与日期写法。单位、月份、星期都由 Intl 给出,不在这里写死文字。

const EAST_ASIAN_STEPS = [1e12, 1e8, 1e4];
const DEFAULT_STEPS = [1e12, 1e9, 1e6, 1e3];
const STEPS = { zh: EAST_ASIAN_STEPS, ja: EAST_ASIAN_STEPS };
const TOKEN_WORDS = { en: "tokens", ja: "トークン", ru: "токенов" };
const NO_DECIMALS_FROM = 1000;
const MOST_DIGITS = 4;
const MICRO_PER_DOLLAR = 1e6;
const WHOLE_DOLLARS_FROM = 100;
const SMALLEST_CENT = 0.01;
const SMALLEST_SHARE = 0.001;
const MONTHS = 12;
const WEEKDAYS = 7;
const FIRST_MONDAY = Date.UTC(2024, 0, 1);
const DAY_MS = 86_400_000;

const languageOf = (locale) => locale.split("-")[0];

// compactParts 把大数拆成 [数字, 单位],例如 ["1,235", "亿"]。最多显示四位数字;
// 先按四位取整再选单位,进位后够到下一个单位就用它:999,950 是 1M,不是 1,000K。
export function compactParts(value, locale) {
  const rounded = Number(value.toPrecision(MOST_DIGITS));
  const step = (STEPS[languageOf(locale)] ?? DEFAULT_STEPS).find((item) => rounded >= item) ?? 1;
  const scaled = value / step;
  const digits = new Intl.NumberFormat(locale, { maximumFractionDigits: scaled >= NO_DECIMALS_FROM ? 0 : 1 }).format(scaled);
  const unit = new Intl.NumberFormat(locale, { notation: "compact" }).formatToParts(step).find((part) => part.type === "compact");
  return [digits, step > 1 && unit ? unit.value : ""];
}

// 英文单位紧跟数字,其余语言中间留一个空格。
export function compactText(value, locale) {
  const [digits, unit] = compactParts(value, locale);
  return [digits, unit].filter(Boolean).join(languageOf(locale) === "en" ? "" : " ");
}

// tokenWord 是跟在数字后面的「token」。
export function tokenWord(locale) {
  return TOKEN_WORDS[languageOf(locale)] ?? "token";
}

// costText 有调用没定价时金额只是下限:向下取整并带加号。没有可计的费用时返回空串。
export function costText({ microUsd, pricedCalls, totalCalls }) {
  if (microUsd <= 0) return "";
  const partial = pricedCalls < totalCalls ? "+" : "";
  const dollars = microUsd / MICRO_PER_DOLLAR;
  if (dollars < SMALLEST_CENT) return `<$${SMALLEST_CENT}${partial}`;
  const digits = dollars < WHOLE_DOLLARS_FROM ? 2 : 0;
  const factor = 10 ** digits;
  // 用整数微美元除:先换成美元再乘回来有浮点误差,0.29 会向下取整成 0.28。
  const units = microUsd / (MICRO_PER_DOLLAR / factor);
  const text = ((partial ? Math.floor(units) : Math.round(units)) / factor).toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits });
  return `$${text}${partial}`;
}

// usageTip 是图上一格的悬停文字:名称、token、费用各占一行。
export function usageTip(name, { tokens, cost }, { locale, showCost }) {
  const amount = showCost && cost ? costText(cost) : "";
  return [name, `${compactText(tokens, locale)} ${tokenWord(locale)}`, amount].filter(Boolean).join("\n");
}

// joinSentences 把几句话连成一段;中文、日文的句号后面不留空格。空的跳过。
export function joinSentences(sentences, locale) {
  return sentences.filter(Boolean).join(languageOf(locale) in STEPS ? "" : " ");
}

// keepClauses 让中文、日文的句子只在标点后面换行,要配合 word-break: keep-all:空格换成不断行的,
// 标点后面补一个看不见的断点(WebKit 在 keep-all 下不把全角标点当断点)。
export function keepClauses(text, locale) {
  if (!(languageOf(locale) in STEPS)) return text;
  return String(text).replaceAll(" ", "\u00a0").replace(/[，、。；]/g, "$&\u200b");
}

// percentText 不足 0.1% 写成「<0.1%」;差一点到全部时不写 100%。
export function percentText(part, whole, locale) {
  const { format } = new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: 1 });
  const share = whole > 0 ? part / whole : 0;
  if (share > 0 && share < SMALLEST_SHARE) return `<${format(SMALLEST_SHARE)}`;
  return format(share < 1 ? Math.min(share, 1 - SMALLEST_SHARE) : 1);
}

const utcFormat = (locale, options) => new Intl.DateTimeFormat(locale, { ...options, timeZone: "UTC" });

export function dayText(date, locale) {
  return utcFormat(locale, { month: "long", day: "numeric" }).format(new Date(`${date}T00:00:00Z`));
}

// 句子里用全称;中文的全称是「十月」「星期二」,短写「10月」「周二」更顺。
const nameStyle = (locale) => (languageOf(locale) === "zh" ? "short" : "long");

export function monthTitle(month, locale) {
  return utcFormat(locale, { month: nameStyle(locale) }).format(Date.UTC(2024, month, 1));
}

export function weekdayTitle(weekday, locale) {
  return utcFormat(locale, { weekday: nameStyle(locale) }).format(FIRST_MONDAY + weekday * DAY_MS);
}

export function monthNames(locale) {
  const format = utcFormat(locale, { month: "short" });
  return Array.from({ length: MONTHS }, (_, month) => format.format(Date.UTC(2024, month, 1)));
}

// weekdayNames 从周一排起,与账本的 7×24 表同序。
export function weekdayNames(locale) {
  const format = utcFormat(locale, { weekday: "short" });
  return Array.from({ length: WEEKDAYS }, (_, day) => format.format(FIRST_MONDAY + day * DAY_MS));
}
