import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";

const { createSSRApp } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { buildAnnualReview } = await import("../src/state/annualReview.js");
const { default: AnnualReport } = await import("../src/components/usage/annual/AnnualReport.vue");

const MONTHS = 12;
const PRIVATE_MODEL = "acme-secret-70b";
const PRICING = { officialModels: [{ model: "claude-opus-5-5" }, { model: "gpt-5.6-sol" }] };
const PRICE_WORDS = /\$|费用|金额|价格|单价|公开价|账单/;

const tokens = (count) => ({ input: 1, cacheRead: count - 1, cacheWrite: 0, output: 0 });
const cost = (knownMicroUsd) => ({ knownMicroUsd, approximateMicroUsd: 0, pricedCalls: 1, totalCalls: 1 });
const day = (date, count) => ({ date, calls: 1, tokens: tokens(count), cost: cost(count * 1_000_000) });
const datesOf = (month, count) => Array.from({ length: count }, (_, index) => `2026-${month}-${String(index + 1).padStart(2, "0")}`);

// 按「月份 → 当月每天的 token」造一份账本;leaders 里依次是各月的主力模型。
function ledger(months, leaders) {
  const days = Object.entries(months).flatMap(([month, dates]) => datesOf(month, dates).map((date) => day(date, 100)));
  const totals = Array.from({ length: MONTHS }, (_, index) => 100 * (months[String(index + 1).padStart(2, "0")] ?? 0));
  const group = (key, monthlyTokens) => {
    const total = monthlyTokens.reduce((sum, value) => sum + value, 0);
    return { key, tokens: tokens(total), cost: cost(total * 1_000_000), monthlyTokens };
  };
  const weekdayHours = Array.from({ length: 7 }, () => Array(24).fill(0));
  weekdayHours[2][15] = 500;
  return {
    year: 2026, firstYear: 2026, lastYear: 2026, days, weekdayHours,
    models: [...new Set(Object.values(leaders))].map((key) =>
      group(key, totals.map((value, index) => (leaders[String(index + 1).padStart(2, "0")] === key ? value : 0)))),
    tools: [group("claude-code", totals)],
  };
}

const YEAR = ledger({ "03": 4, "04": 4, "05": 5 }, { "03": "gpt-5.6-sol", "04": PRIVATE_MODEL, "05": "claude-opus-5-5" });

async function render({ summary = YEAR, cursorDays = [], view = {} } = {}) {
  const review = buildAnnualReview({ year: 2026, today: "2026-12-23", summary, cursorDays, pricing: PRICING });
  const warnings = [];
  const app = createSSRApp(AnnualReport, { review, view: { locale: "zh-CN", theme: "night", figure: "rings", showCost: true, ...view } });
  app.config.warnHandler = (message) => { warnings.push(message); };
  const html = await renderToString(app);
  assert.deepEqual(warnings, []);
  return html;
}

const has = (html, name) => new RegExp(`class="${name}[ "]`).test(html);

test("显示费用时,合计、每个月、每个模型和悬停文字都有金额", async () => {
  const html = await render();
  assert.match(html, /<b>\$1,300<\/b>/);
  assert.match(html, /class="ar-month-cost">\$500</);
  assert.match(html, /data-tip="5月1日\n100 token\n\$100"/);
  assert.match(html, /按各模型的公开价折算/);
});

test("关掉费用后,整份报告连同悬停文字没有一处金额,也不提价格", async () => {
  const html = await render({ view: { showCost: false } });
  assert.doesNotMatch(html, PRICE_WORDS);
  assert.match(html, /data-tip="5月1日\n100 token"/);
});

test("一分钱都没算出来时,不留一整列空的费用,只说明查不到价格", async () => {
  const cursorDays = datesOf("05", 3).map((date) => ({ date, providerCalls: 1, promptTokensTotal: 100, requestTokensTotal: 100, models: [] }));
  const html = await render({ summary: null, cursorDays });
  assert.doesNotMatch(html, />费用</);
  assert.doesNotMatch(html, /—/);
  assert.match(html, /用到的模型在价格表里查不到价格/);
});

test("没有公开名字的模型,原名不出现在报告的任何地方", async () => {
  const html = await render();
  assert.ok(!html.includes(PRIVATE_MODEL));
  assert.ok(!html.includes("acme"));
  assert.match(html, /其他模型/);
});

test("只用过一天:不画月份、日历和时段,表里也没有小柱子", async () => {
  const html = await render({ summary: ledger({ "05": 1 }, { "05": "claude-opus-5-5" }) });
  for (const name of ["ar-months", "ar-calendar", "ar-punch", "ar-bars"]) assert.ok(!has(html, name), name);
  assert.match(html, /只有5月1日这一天/);
  assert.match(html, /全部来自 Claude Code/);
});

test("只用过一个月:有日历,没有月份图和小柱子;满一周才画时段", async () => {
  const render9 = await render({ summary: ledger({ "05": 9 }, { "05": "claude-opus-5-5" }) });
  assert.deepEqual(["ar-months", "ar-calendar", "ar-punch", "ar-bars"].map((name) => has(render9, name)), [false, true, true, false]);
  const render6 = await render({ summary: ledger({ "05": 6 }, { "05": "claude-opus-5-5" }) });
  assert.ok(!has(render6, "ar-punch"));
});

test("只用 Grok Build:不画时段,说明日期按 UTC", async () => {
  const cursorDays = datesOf("05", 9).map((date) => ({ date, providerCalls: 1, promptTokensTotal: 100, requestTokensTotal: 100, models: [] }));
  const html = await render({ summary: null, cursorDays });
  assert.ok(!has(html, "ar-punch"));
  assert.match(html, /全部来自 Grok Build/);
  assert.match(html, /日期按 UTC/);
});

test("报告的颜色跟着分享图的图案走", async () => {
  const cellColors = (html) => [...html.matchAll(/ar-calendar-days[\s\S]*?<\/div>/g)].join("").match(/background:rgb\([^)]+\)/g);
  const [rings, feather] = await Promise.all(["rings", "feather"].map((figure) => render({ view: { figure } })));
  assert.equal(new Set(cellColors(rings)).size, 3, "三个月各由一个模型领头");
  assert.notDeepEqual(cellColors(rings), cellColors(feather));
});
