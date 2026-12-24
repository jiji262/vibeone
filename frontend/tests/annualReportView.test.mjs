import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";

const { createSSRApp } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { buildAnnualReview } = await import("../src/state/annualReview.js");
const { default: AnnualReport } = await import("../src/components/usage/annual/AnnualReport.vue");
const { BRAND_PATHS } = await import("../src/utils/brandMark.js");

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
  const app = createSSRApp(AnnualReport, { review, view: { locale: "zh-CN", theme: "night", figure: "rings", showCost: true, format: "pdf", ...view } });
  app.config.warnHandler = (message) => { warnings.push(message); };
  const html = await renderToString(app);
  assert.deepEqual(warnings, []);
  return html.replaceAll("\u00a0", " ").replaceAll("\u200b", "");
}
const inBoth = (check) => Promise.all(["image", "pdf"].map(async (format) => check(await render({ view: { format } }), format)));

const has = (html, name) => new RegExp(`class="${name}[ "]`).test(html);

test("显示费用时,每个月、每个模型和悬停文字都有金额", () => inBoth((html) => {
  assert.match(html, /class="ar-month-cost">\$500</);
  assert.match(html, /<th scope="row"[^>]*>claude-opus-5-5<\/th>(?:(?!<\/tr>).)*<td>\$500<\/td><\/tr>/s);
  assert.match(html, /data-tip="5月1日\n100 token\n\$100"/);
  assert.match(html, /按各模型的公开价折算/);
}));

test("关掉费用后,两种格式的整份报告连同悬停文字都没有一处金额,也不提价格", async () => {
  for (const format of ["image", "pdf"]) {
    const html = await render({ view: { format, showCost: false } });
    assert.doesNotMatch(html, PRICE_WORDS);
    assert.match(html, /data-tip="5月1日\n100 token"/);
  }
});

test("没有费用这一列时,横条那一行也跟着少占一列,不多出空列", async () => {
  const columns = async (showCost) => {
    const html = await render({ view: { format: "image", showCost } });
    const [head] = /<thead>.*?<\/thead>/s.exec(html);
    return [head.match(/<t[dh][ >]/g).length, Number(/class="ar-share-line"[^>]*><td colspan="(\d)"/.exec(html)[1])];
  };
  assert.deepEqual(await columns(true), [4, 4]);
  assert.deepEqual(await columns(false), [3, 3]);
});

test("两种格式都写着仓库链接:长图结尾带二维码,PDF 封面和每页页脚都能点开", () => inBoth((html, format) => {
  assert.match(html, /github\.com\/jiji262\/vibeone/);
  assert.equal(has(html, "ar-code"), format === "image");
  assert.equal((html.match(/data-repo/g) ?? []).length, format === "pdf" ? 2 : 0);
}));

test("落款里的标志就是品牌图形,一个 1 加两道弧", () => inBoth((html) => {
  const [mark] = /<svg class="ar-mark".*?<\/svg>/s.exec(html);
  assert.deepEqual([...mark.matchAll(/ d="([^"]+)"/g)].map((match) => match[1]), Object.values(BRAND_PATHS));
}));

test("PDF 先是封面,正文从第 2 页编号;长图不编号", () => inBoth((html, format) => {
  assert.equal(html.match(/<article/g).length, format === "pdf" ? 2 : 1);
  assert.equal(/ar-page-number">2 \/ 2</.test(html), format === "pdf");
}));

test("读屏软件能从图的名字里听到全年合计", () => inBoth((html) => {
  assert.match(html, /<canvas[^>]* aria-label="2026 年度回顾分享图：1,300 token，\$1,300"/);
}));

test("颜色代表哪个模型,在第一张用到颜色的图下面就写明", () => inBoth((html) => {
  const [legendText] = /class="ar-legend".*?<\/ul>/s.exec(html);
  assert.deepEqual([...legendText.matchAll(/<\/i>([^<]+)</g)].map((match) => match[1]), ["gpt-5.6-sol", "claude-opus-5-5", "其余的模型"]);
  assert.ok(html.indexOf("ar-months") < html.indexOf("ar-legend") && html.indexOf("ar-legend") < html.indexOf("ar-calendar"));
}));

test("长图里日历拆成上下半年,模型用横条;PDF 里日历是一整年,模型用十二个月的小柱子", () => inBoth((html, format) => {
  assert.equal(html.match(/class="ar-calendar-part"/g).length, format === "image" ? 2 : 1);
  assert.equal(has(html, "ar-bars"), format === "pdf");
  assert.equal(has(html, "ar-share-line"), format === "image");
}));

test("没有公开名字的模型用得最多时,横条以它为准,不会比整行还宽", async () => {
  const html = await render({ summary: ledger({ "03": 1, "04": 9 }, { "03": "gpt-5.6-sol", "04": PRIVATE_MODEL }), view: { format: "image" } });
  const widths = [...html.matchAll(/ar-share-line".*?width:([\d.]+)%/gs)].map((match) => Number(match[1]));
  assert.ok(widths.length >= 3 && widths.every((width) => width > 0 && width <= 100), String(widths));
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
  assert.ok(has(html, "ar-share-line"), "没有小柱子时改用横条");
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
