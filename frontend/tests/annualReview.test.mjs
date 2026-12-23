import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

const { createModelCatalog } = await import("../src/state/annualModels.js");
const { availableYears, buildAnnualReview, defaultYear } = await import("../src/state/annualReview.js");
const { OTHER_TONE, TONE_COUNT } = await import("../src/utils/annualPoster/palette.js");

const MONTHS = 12;
const price = (model, rates, route = {}) => ({ provider: "openai", model, billingSurface: "api", region: "global", tier: "default", rates, ...route });
const PRICING = {
  currentPrices: [
    price("gpt-5.6-sol", { input: "4", cacheRead: "0.4", cacheWrite: "5", output: "20" }),
    price("claude-opus-5-5", { input: "4", cacheRead: "0.2", cacheWrite: null, cacheWrite5m: "5", cacheWrite1h: "8", output: "20" }),
    price("gpt-5.4", { input: "2.5", cacheRead: "0.25", output: "15" }),
  ],
  officialModels: [{ provider: "openai", model: "gpt-5.4-mini" }],
  communityModels: [{ provider: "openai", model: "kimi-k3", count: 3 }],
  modelAliases: { "my-secret-alias": "gpt-5.6-sol" },
};
const tokens = (input, cacheRead = 0, cacheWrite = 0, output = 0) => ({ input, cacheRead, cacheWrite, output });
const cost = (knownMicroUsd, pricedCalls = 1, totalCalls = pricedCalls, approximateMicroUsd = 0) => ({ knownMicroUsd, approximateMicroUsd, pricedCalls, totalCalls });
const monthly = (index, value) => Array.from({ length: MONTHS }, (_, month) => (month === index ? value : 0));
const hours = (cells = []) => {
  const grid = Array.from({ length: 7 }, () => Array(24).fill(0));
  cells.forEach(([row, hour, value]) => { grid[row][hour] = value; });
  return grid;
};

function ledger(overrides = {}) {
  return {
    year: 2026, firstYear: 2026, lastYear: 2026,
    days: [
      { date: "2026-03-01", calls: 2, tokens: tokens(10, 80, 5, 5), cost: cost(1_000_000, 2) },
      { date: "2026-03-02", calls: 1, tokens: tokens(50), cost: cost(500_000, 1) },
    ],
    weekdayHours: hours([[6, 9, 100], [0, 10, 50]]),
    models: [
      { key: "claude-opus-5-5", tokens: tokens(60, 40), cost: cost(1_500_000, 2), monthlyTokens: monthly(2, 100) },
      { key: "chatgpt/gpt-5.6-sol", tokens: tokens(0, 40, 5, 5), cost: cost(0, 1), monthlyTokens: monthly(2, 50) },
    ],
    tools: [
      { key: "claude-code", tokens: tokens(60, 40), cost: cost(1_500_000, 2), monthlyTokens: monthly(2, 100) },
      { key: "codex", tokens: tokens(0, 40, 5, 5), cost: cost(0, 1), monthlyTokens: monthly(2, 50) },
    ],
    ...overrides,
  };
}

// 与 usage.json 的真实形态一致:只给 prompt 合计与请求合计,渠道名在 provider 里。
const usage = (input, cacheRead, cacheWrite, output, calls) => ({
  cacheReadTokens: cacheRead, cacheWriteTokens: cacheWrite, providerCalls: calls,
  promptTokensTotal: input + cacheRead + cacheWrite, requestTokensTotal: input + cacheRead + cacheWrite + output,
});
const cursorDay = (date, total, models = []) => ({ date, ...usage(...total), models });
const cursorModel = (model, total, provider = "客户甲的渠道") => ({ model, provider, ...usage(...total) });
const review = (options = {}) => buildAnnualReview({ year: 2026, today: "2026-12-23", summary: ledger(), cursorDays: [], pricing: PRICING, ...options });

test("账本与 Cursor 合并:同一天相加,不同天并列,四个分量不重叠", () => {
  const result = review({ cursorDays: [
    cursorDay("2026-03-02", [1, 2, 3, 4, 2], [cursorModel("gpt-5.6-sol", [1, 2, 3, 4, 2])]),
    cursorDay("2026-05-09", [100, 0, 0, 0, 1], [cursorModel("gpt-5.6-sol", [100, 0, 0, 0, 1])]),
  ] });
  assert.deepEqual(result.days.map((day) => [day.date, day.tokens]), [["2026-03-01", 100], ["2026-03-02", 60], ["2026-05-09", 100]]);
  assert.equal(result.totals.tokens, 260);
  assert.deepEqual(result.totals.parts, { input: 161, cacheRead: 82, cacheWrite: 8, output: 9 });
  assert.equal(result.totals.calls, 6);
  assert.deepEqual(result.months.map((month) => month.tokens), [0, 0, 160, 0, 100, 0, 0, 0, 0, 0, 0, 0]);
  assert.deepEqual(result.tools.map((tool) => [tool.id, tool.tokens]), [["cursor", 110], ["claude-code", 100], ["codex", 50]]);
  assert.equal(result.hasCursor, true);
});

test("Cursor 按今天的官方价折算:分量各乘各的单价,同一模型与账本合成一行", () => {
  const result = review({ cursorDays: [cursorDay("2026-03-02", [10, 20, 30, 40, 2], [cursorModel("openai/GPT-5.6-Sol", [10, 20, 30, 40, 2])])] });
  const expected = 10 * 4 + 20 * 0.4 + 30 * 5 + 40 * 20;
  const cursor = result.tools.find((tool) => tool.id === "cursor");
  assert.deepEqual(cursor.cost, { microUsd: expected, approximateMicroUsd: 0, pricedCalls: 2, totalCalls: 2 });
  assert.equal(result.totals.cost.microUsd, 1_500_000 + expected);
  const sol = result.models.find((model) => model.name === "gpt-5.6-sol");
  assert.equal(sol.tokens, 150);
  assert.equal(sol.monthly[2], 150);
});

test("没有公开价、没有模型记录的 Cursor 用量计入 token,但不计费,金额因此是下限", () => {
  const result = review({ cursorDays: [
    cursorDay("2026-04-01", [100, 0, 0, 0, 5], [cursorModel("acme-flash", [30, 0, 0, 0, 2])]),
    cursorDay("2026-04-02", [7, 0, 0, 0, 1]),
  ] });
  const cursor = result.tools.find((tool) => tool.id === "cursor");
  assert.equal(cursor.tokens, 107);
  assert.deepEqual(cursor.cost, { microUsd: 0, approximateMicroUsd: 0, pricedCalls: 0, totalCalls: 6 });
  assert.deepEqual(result.totals.cost, { microUsd: 1_500_000, approximateMicroUsd: 0, pricedCalls: 3, totalCalls: 9 });
  assert.equal(result.models.at(-1).name, "", "没有公开名字的归到最后一行");
  assert.equal(result.models.at(-1).tokens, 107);
});

test("缺某个分量的单价时整条不计费,而不是当成免费", () => {
  const rates = (model, total) => review({ cursorDays: [cursorDay("2026-04-01", total, [cursorModel(model, total)])] })
    .tools.find((tool) => tool.id === "cursor").cost;
  assert.equal(rates("gpt-5.4", [1, 0, 9, 0, 1]).pricedCalls, 0);
  assert.equal(rates("gpt-5.4", [2, 0, 0, 0, 1]).microUsd, 5);
  assert.equal(rates("claude-opus-5-5", [0, 0, 2, 0, 1]).microUsd, 10, "没标时长的缓存写入按 5 分钟档");
});

test("一个模型对上多个互相矛盾的价格时不猜", () => {
  const catalog = createModelCatalog({ currentPrices: [
    price("m", { input: "1", output: "2" }), price("m", { input: "3", output: "4" }),
    price("n", { input: "1", output: "2" }), price("n", { input: "9", output: "9" }, { tier: "priority" }),
  ] });
  assert.equal(catalog.rates("m"), null);
  assert.deepEqual(catalog.rates("n"), { input: "1", output: "2" });
});

test("用户给私有模型配的别名只用来定价,名字仍归入其他", () => {
  const result = review({ cursorDays: [cursorDay("2026-04-01", [10, 0, 0, 0, 1], [cursorModel("my-secret-alias", [10, 0, 0, 0, 1])])] });
  assert.equal(result.tools.find((tool) => tool.id === "cursor").cost.microUsd, 40);
  assert.equal(result.models.at(-1).name, "");
});

test("私有模型名、渠道名、未知工具名都不进视图模型", () => {
  const secrets = ["acme-internal-70b", "客户甲的渠道", "my-secret-alias", "side-project-cli", "acme-flash"];
  const summary = ledger();
  summary.models.push({ key: "acme-internal-70b", tokens: tokens(5), cost: cost(0, 0, 1), monthlyTokens: monthly(2, 5) });
  summary.tools.push({ key: "side-project-cli", tokens: tokens(5), cost: cost(0, 0, 1), monthlyTokens: monthly(2, 5) });
  const result = review({ summary, cursorDays: [cursorDay("2026-04-01", [9, 0, 0, 0, 3], [
    cursorModel("my-secret-alias", [4, 0, 0, 0, 1]), cursorModel("acme-flash", [5, 0, 0, 0, 2]),
  ])] });
  const text = JSON.stringify(result);
  for (const secret of secrets) assert.equal(text.includes(secret), false, secret);
  assert.equal(result.tools.at(-1).id, "other");
});

test("公开名字去掉路由前缀与日期后缀,社区价格表里的名字也算公开", () => {
  const { publicName } = createModelCatalog(PRICING);
  assert.equal(publicName(" anthropic/claude-opus-5-5-20261001 "), "claude-opus-5-5");
  assert.equal(publicName("gpt-5.4-2026-03-05"), "gpt-5.4");
  assert.equal(publicName("Kimi-K3"), "kimi-k3");
  assert.equal(publicName("gpt-5.4-mini"), "gpt-5.4-mini");
  assert.equal(publicName("my-relay/gpt-5.4"), "gpt-5.4", "前缀可能是渠道名,只留最后一段");
  assert.equal(publicName(undefined), "");
});

test("模型超过八个时,其余与没有公开名字的合成一行放最后", () => {
  const names = Array.from({ length: 10 }, (_, index) => `public-${index}`);
  const summary = ledger({ models: [
    { key: "private", tokens: tokens(1000), cost: cost(0, 0, 1), monthlyTokens: monthly(0, 1000) },
    ...names.map((key, index) => ({ key, tokens: tokens(100 - index), cost: cost(1, 1), monthlyTokens: monthly(1, 100 - index) })),
  ] });
  const result = review({ summary, pricing: { ...PRICING, officialModels: names.map((model) => ({ model })) } });
  assert.deepEqual(result.models.map((model) => model.name), [...names.slice(0, 8), ""]);
  assert.equal(result.models.at(-1).tokens, 1000 + 92 + 91);
  assert.equal(result.models.at(-1).monthly[1], 92 + 91);
});

test("连续天数跨月照算,最忙的一天取 token 最多的那天", () => {
  const day = (date, value) => ({ date, calls: 1, tokens: tokens(value), cost: cost(0) });
  const result = review({ summary: ledger({ days: [
    day("2026-01-05", 1), day("2026-02-27", 2), day("2026-02-28", 9), day("2026-03-01", 3), day("2026-03-05", 9),
  ] }) });
  assert.deepEqual(result.streak, { days: 3, from: "2026-02-27", to: "2026-03-01" });
  assert.deepEqual([result.peak.date, result.peak.tokens], ["2026-02-28", 9]);
  assert.deepEqual([result.firstDate, result.lastDate, result.days.length], ["2026-01-05", "2026-03-05", 5]);
});

test("只算所选年份;Cursor 没有时段数据,只用 Cursor 时不给时段", () => {
  const result = review({
    summary: ledger({ days: [], models: [], tools: [], weekdayHours: hours(), firstYear: 0, lastYear: 0 }),
    cursorDays: [cursorDay("2025-12-31", [5, 0, 0, 0, 1]), cursorDay("2026-01-01", [7, 0, 0, 0, 1]), cursorDay("2026-01-02", [0, 0, 0, 0, 0])],
  });
  assert.deepEqual(result.days.map((day) => day.date), ["2026-01-01"]);
  assert.equal(result.hours, null);
  assert.equal(review().hours[6][9], 100);
});

test("日历画到今天为止;过去的年份画满,UTC 日期比本地早一天时也不丢最后一格", () => {
  assert.equal(review({ today: "2026-12-23" }).until, "2026-12-23");
  assert.equal(review({ today: "2027-01-08" }).until, "2026-12-31");
  assert.equal(review({ today: "2026-03-01", cursorDays: [cursorDay("2026-03-02", [1, 0, 0, 0, 1])] }).until, "2026-03-02");
});

test("没有任何用量时返回空的一年,不抛错", () => {
  const result = review({ summary: { days: [], models: [], tools: [], weekdayHours: [] }, pricing: undefined });
  assert.equal(result.days.length, 0);
  assert.equal(result.totals.tokens, 0);
  assert.equal(result.streak.days, 0);
  assert.equal(result.peak, null);
});

test("年份列表由账本与有用量的 Cursor 日子合起来,从新到旧", () => {
  const cursorDays = [cursorDay("2024-05-01", [1, 0, 0, 0, 1]), cursorDay("2023-05-01", [0, 0, 0, 0, 0])];
  assert.deepEqual(availableYears({ firstYear: 2025, lastYear: 2026 }, cursorDays), [2026, 2025, 2024]);
  assert.deepEqual(availableYears({ firstYear: 0, lastYear: 0 }, []), []);
});

test("一月默认回顾上一年,其余月份默认当年;没有数据就退到最近有数据的一年", () => {
  assert.equal(defaultYear(new Date(2027, 0, 31)), 2026);
  assert.equal(defaultYear(new Date(2026, 11, 23)), 2026);
  assert.equal(defaultYear(new Date(2027, 1, 1)), 2027);
});

// 每个模型写成 [名字, { 月份下标: token }];有用量的月份在一号各记一天。
function monthlyLedger(models) {
  const rows = models.map(([key, used]) => ({
    key, cost: cost(0), tokens: tokens(Object.values(used).reduce((sum, value) => sum + value, 0)),
    monthlyTokens: Array.from({ length: MONTHS }, (_, month) => used[month] ?? 0),
  }));
  const days = Array.from({ length: MONTHS }, (_, month) => ({
    date: `2026-${String(month + 1).padStart(2, "0")}-01`, calls: 1, cost: cost(0),
    tokens: tokens(rows.reduce((sum, row) => sum + row.monthlyTokens[month], 0)),
  })).filter((day) => day.tokens.input > 0);
  return ledger({ models: rows, days, tools: [] });
}
const publicly = (...names) => ({ ...PRICING, officialModels: names.map((model) => ({ model })) });
const tonesOf = (result) => result.days.map((day) => day.tone);

test("颜色跟着当月用得最多的模型走:从早到晚依次给,没当过主力的模型是灰色", () => {
  const names = ["m1", "m2", "m3", "m4", "m5", "helper"];
  const result = review({ pricing: publicly(...names), summary: monthlyLedger([
    ["m1", { 0: 10 }], ["m2", { 1: 10, 2: 10 }], ["m3", { 3: 10 }], ["m4", { 4: 10 }], ["m5", { 5: 10, 6: 90 }], ["helper", { 0: 9, 6: 50 }],
  ]) });
  assert.deepEqual(tonesOf(result), [0, 1, 1, 2, 3, 4, 4]);
  const tones = Object.fromEntries(result.models.map((model) => [model.name, model.tone]));
  assert.deepEqual(tones, { m1: 0, m2: 1, m3: 2, m4: 3, m5: 4, helper: OTHER_TONE });
});

test("不到五个主力时从后往前取色;换回用过的模型,颜色也换回去", () => {
  const result = review({ pricing: publicly("a", "b"), summary: monthlyLedger([["a", { 0: 5, 2: 5 }], ["b", { 1: 5, 3: 5 }]]) });
  assert.deepEqual(tonesOf(result), [TONE_COUNT - 2, TONE_COUNT - 1, TONE_COUNT - 2, TONE_COUNT - 1]);
  assert.deepEqual(tonesOf(review()), [TONE_COUNT - 1, TONE_COUNT - 1], "全年一个主力就是最后一色");
});

test("主力超过五个时,最近的五个有颜色,更早的归成灰色", () => {
  const names = Array.from({ length: 7 }, (_, index) => `m${index}`);
  const result = review({ pricing: publicly(...names), summary: monthlyLedger(names.map((name, index) => [name, { [index]: 100 - index }])) });
  assert.deepEqual(tonesOf(result), [OTHER_TONE, OTHER_TONE, 0, 1, 2, 3, 4]);
  const comeback = review({ pricing: publicly(...names), summary: monthlyLedger([["m0", { 0: 9, 6: 9 }], ...names.slice(1, 6).map((name, index) => [name, { [index + 1]: 9 }])]) });
  assert.deepEqual(tonesOf(comeback), [0, OTHER_TONE, 1, 2, 3, 4, 0], "年底又换回来的老模型算最近的");
});

test("有颜色的模型一定单独列出来,用得再少也不并进其他:模型表就是颜色的图例", () => {
  const big = Array.from({ length: 9 }, (_, index) => `big-${index}`);
  const result = review({ pricing: publicly("early", ...big), summary: monthlyLedger([
    ["early", { 0: 1 }], ...big.map((name, index) => [name, { 1: 1000 - index }]),
  ]) });
  assert.deepEqual(result.models.map((model) => model.name), [...big.slice(0, 7), "early", ""]);
  assert.equal(result.models.find((model) => model.name === "early").tone, TONE_COUNT - 2);
  assert.equal(result.models.at(-1).tokens, 1000 - 7 + 1000 - 8);
});

test("没有公开名字的模型当了主力,那个月是灰色;几个小的合起来不能挤掉真正的主力", () => {
  const led = review({ pricing: publicly("a"), summary: monthlyLedger([["a", { 0: 5, 1: 5 }], ["acme-private", { 1: 6 }]]) });
  assert.deepEqual(tonesOf(led), [TONE_COUNT - 1, OTHER_TONE]);
  assert.equal(JSON.stringify(led).includes("acme"), false);
  const crowded = review({ pricing: publicly("a"), summary: monthlyLedger([["a", { 0: 5 }], ["acme-1", { 0: 4 }], ["acme-2", { 0: 4 }]]) });
  assert.deepEqual(tonesOf(crowded), [TONE_COUNT - 1]);
});

test("Cursor 里没有公开名字的模型也各算各的,原名不进返回值", () => {
  const cursorDays = [cursorDay("2026-04-01", [13, 0, 0, 0, 3], [
    cursorModel("gpt-5.4", [5, 0, 0, 0, 1]), cursorModel("acme-1", [4, 0, 0, 0, 1]), cursorModel("acme-2", [4, 0, 0, 0, 1]),
  ])];
  const result = review({ summary: ledger({ days: [], models: [], tools: [] }), cursorDays });
  assert.deepEqual(tonesOf(result), [TONE_COUNT - 1]);
  assert.deepEqual(result.models.map((model) => [model.name, model.tokens]), [["gpt-5.4", 5], ["", 8]]);
  assert.equal(result.topModel, "gpt-5.4");
  assert.equal(JSON.stringify(result).includes("acme"), false);
});

test("用得最多的模型没有公开名字、或者根本没记下名字时,topModel 是空串", () => {
  assert.equal(review().topModel, "claude-opus-5-5");
  assert.equal(review({ pricing: publicly("a"), summary: monthlyLedger([["a", { 0: 5 }], ["acme-private", { 1: 6 }]]) }).topModel, "");
  const unrecorded = [cursorDay("2026-04-01", [1000, 0, 0, 0, 1])];
  assert.equal(review({ cursorDays: unrecorded }).topModel, "");
  assert.equal(review({ summary: ledger({ days: [], models: [], tools: [] }) }).topModel, "");
});

test("Cursor 早期没记模型的月份是灰色;一个月都认不出时,整张图用最后一色", () => {
  const unknown = cursorDay("2026-02-01", [9, 0, 0, 0, 1]);
  const known = cursorDay("2026-04-01", [9, 0, 0, 0, 1], [cursorModel("gpt-5.4", [9, 0, 0, 0, 1])]);
  const summary = ledger({ days: [], models: [], tools: [] });
  assert.deepEqual(tonesOf(review({ summary, cursorDays: [unknown, known] })), [OTHER_TONE, TONE_COUNT - 1]);
  const nameless = review({ summary, cursorDays: [unknown] });
  assert.deepEqual([tonesOf(nameless), nameless.models[0].tone], [[TONE_COUNT - 1], TONE_COUNT - 1]);
});
