import test from "node:test";
import assert from "node:assert/strict";
import { annualStory, DATA_STAYS_LOCAL, legend } from "../src/state/annualStory.js";
import { OTHER_TONE } from "../src/utils/annualPoster/palette.js";

const MONTHS = 12;
const usage = (tokens, extra = {}) => ({
  tokens, calls: 1, parts: { input: 0, cacheRead: tokens, cacheWrite: 0, output: 0 },
  cost: { microUsd: 0, approximateMicroUsd: 0, pricedCalls: 1, totalCalls: 1 }, ...extra,
});
const monthly = (index, tokens) => Array.from({ length: MONTHS }, (_, month) => (month === index ? tokens : 0));

function reviewOf(overrides = {}) {
  const months = Array.from({ length: MONTHS }, (_, month) => ({ month, ...usage(0) }));
  months[4] = { month: 4, ...usage(30) };
  months[9] = { month: 9, ...usage(70) };
  const hours = Array.from({ length: 7 }, () => Array(24).fill(0));
  hours[1][15] = 9;
  return {
    year: 2026, until: "2026-12-23", firstDate: "2026-05-02", lastDate: "2026-10-18",
    days: [{ date: "2026-05-02", tone: 3, ...usage(30) }, { date: "2026-10-17", tone: 4, ...usage(20) }, { date: "2026-10-18", tone: 4, ...usage(50) }],
    months, hours, hasCursor: false,
    models: [{ name: "gpt-5.6-sol", monthly: monthly(4, 60), ...usage(60) }, { name: "", monthly: monthly(9, 40), ...usage(40) }],
    tools: [{ id: "codex", monthly: monthly(4, 75), ...usage(75) }, { id: "claude-code", monthly: monthly(9, 25), ...usage(25) }],
    totals: { ...usage(100), calls: 123_456, cost: { microUsd: 23_456_000_000, approximateMicroUsd: 0, pricedCalls: 97, totalCalls: 100 } },
    streak: { days: 4, from: "2026-10-15", to: "2026-10-18" },
    peak: { date: "2026-10-18", ...usage(50) },
    topModel: "gpt-5.6-sol",
    ...overrides,
  };
}
const story = (overrides, options = {}) => annualStory(reviewOf(overrides), { locale: "zh-CN", theme: "night", figure: "rings", showCost: true, format: "pdf", ...options });
const textOf = (value) => JSON.stringify(value);

test("每一节的标题就是结论:月份、连续天数、时段、工具、模型、构成", () => {
  const result = story();
  assert.equal(result.lead.title, "5月2日到10月18日，有 3 天在用，共 123,456 次模型调用。");
  assert.equal(result.months.title, "10月用得最多");
  assert.match(result.months.note, /占全年的 70%/);
  assert.equal(result.calendar.title, "最长连续用了 4 天");
  assert.match(result.calendar.note, /10月15日到10月18日.*10月18日/);
  assert.equal(result.hours.title, "15:00–16:00 用得最多");
  assert.match(result.hours.note, /周二/);
  assert.equal(result.tools.title, "Codex 占 75%");
  assert.equal(result.models.title, "用得最多的模型是 gpt-5.6-sol");
  assert.equal(result.parts.title, "100% 是缓存读取");
});

test("只有一天时不说「从哪天到哪天」,没有连续用过时不提连续", () => {
  const one = [{ date: "2026-05-02", ...usage(30) }];
  assert.equal(story({ days: one, firstDate: "2026-05-02", lastDate: "2026-05-02" }).lead.title, "只有5月2日这一天，共 123,456 次模型调用。");
  assert.equal(story({ streak: { days: 1, from: "2026-05-02", to: "2026-05-02" } }).calendar.title, "有 3 天在用");
  assert.match(story().notes.items.join(""), /平方根/);
  assert.doesNotMatch(story({ days: one }).notes.items.join(""), /平方根/);
});

test("只有一个工具时不说占比", () => {
  assert.equal(story({ tools: [{ id: "cursor", monthly: monthly(1, 5), ...usage(5) }] }).tools.title, "全部来自 Grok Build");
});

test("用得最多的模型没有公开名字时,不把第二名说成第一", () => {
  assert.equal(story({ topModel: "" }).models.title, "有公开名字的模型里，用得最多的是 gpt-5.6-sol");
  assert.equal(story({ topModel: "", models: [{ name: "", monthly: monthly(1, 5), ...usage(5) }] }).models.title, "没有能公开显示名字的模型");
});

test("有 Grok Build 时说明它不进时段图、日期按 UTC、价格取今天的;没有时一句不提", () => {
  const cursorCosting = (microUsd) => ({ hasCursor: true, tools: [...reviewOf().tools, { id: "cursor", monthly: monthly(4, 5), ...usage(5, { cost: { ...usage(5).cost, microUsd } }) }] });
  const withCursor = story(cursorCosting(1_000_000));
  assert.match(withCursor.hours.note, /Grok Build/);
  assert.match(withCursor.notes.items.join(""), /Grok Build.*UTC/);
  assert.match(withCursor.notes.items.join(""), /Grok Build.*今天的公开价/);
  assert.doesNotMatch(story(cursorCosting(0)).notes.items.join(""), /今天的公开价/, "Grok Build 用的模型都查不到价格时,不说它折算过");
  assert.doesNotMatch(textOf(story()), /Grok Build/);
});

test("费用说明:没定价的占比、社区价部分只在有的时候才写", () => {
  const plain = story().notes.items.join("");
  assert.match(plain, /3% 的调用没有价格/);
  assert.doesNotMatch(plain, /社区/);
  const priced = { ...reviewOf().totals, cost: { microUsd: 23_456_000_000, approximateMicroUsd: 5_000_000, pricedCalls: 100, totalCalls: 100 } };
  const full = story({ totals: priced }).notes.items.join("");
  assert.doesNotMatch(full, /没有价格/);
  assert.match(full, /\$5\.00.*社区价格表/);
  const partly = { ...reviewOf().totals, cost: { microUsd: 299_000, approximateMicroUsd: 299_000, pricedCalls: 9, totalCalls: 10 } };
  assert.match(story({ totals: partly }).notes.items.join(""), /其中 \$0\.29 按社区价格表/, "总额向下取整成 $0.29+,其中的一部分不能写成 $0.30");
});

test("一分钱都没算出来时,只说查不到价格,不解释怎么折算", () => {
  const totals = (pricedCalls) => ({ ...reviewOf().totals, cost: { microUsd: 0, approximateMicroUsd: 0, pricedCalls, totalCalls: 100 } });
  const priceNotes = (pricedCalls) => story({ hasCursor: true, totals: totals(pricedCalls) }).notes.items.map(String).filter((note) => /价|费用|金额|账单/.test(note));
  assert.deepEqual(priceNotes(0), ["用到的模型在价格表里查不到价格，没有算出费用。"]);
  assert.deepEqual(priceNotes(100), []);
});

test("平方根的说明只提图上有的东西:选了羽毛才说羽枝", () => {
  const scale = (figure) => story({}, { figure }).notes.items.map(String).find((note) => note.includes("平方根"));
  assert.equal(scale("rings"), "日历的颜色按用量的平方根画，差得很多的日子也都看得清。");
  assert.equal(scale("feather"), "日历的颜色和羽枝的长短按用量的平方根画，差得很多的日子也都看得清。");
});

test("关掉费用后全文没有金额,也不解释价格", () => {
  assert.doesNotMatch(textOf(story({ hasCursor: true }, { showCost: false })), /\$|费用|金额|价格|公开价/);
});

test("最后一节第一句就说数据在哪,换格式、换图案、关掉费用都在", () => {
  assert.equal(DATA_STAYS_LOCAL, "年度回顾用到的所有数据都保存在本机，不会上传到服务器。");
  for (const options of [{}, { format: "image" }, { figure: "feather", theme: "day" }, { showCost: false }]) {
    const { notes } = story({}, options);
    assert.deepEqual([notes.title, notes.note], ["关于这些数据", DATA_STAYS_LOCAL]);
  }
});

test("有「其他模型」这一行时,说明里面有哪几种", () => {
  assert.match(story().notes.items.join(""), /「其他模型」包括没有公开名字的、用得较少的，以及没有记下名字的模型。/);
  assert.doesNotMatch(story({ models: [{ name: "gpt-5.6-sol", monthly: monthly(1, 5), ...usage(5) }] }).notes.items.join(""), /其他模型/);
});

test("看图的说明跟着主题说「亮」或「深」;全年一种颜色时不解释颜色", () => {
  assert.match(story().months.note, /越亮用得越多。颜色是当月用得最多的模型。$/);
  assert.match(story({}, { theme: "day" }).months.note, /越深用得越多/);
  const single = story({ days: reviewOf().days.map((day) => ({ ...day, tone: 4 })) });
  assert.doesNotMatch(single.months.note, /颜色/);
});

test("长图的图案没有自带说明,由开头补上;PDF 的封面自己有,不重复", () => {
  assert.equal(story({}, { format: "image" }).lead.note, "一圈是一天，越宽用得越多，颜色是当月用得最多的模型");
  assert.match(story({}, { format: "image", figure: "feather" }).lead.note, /^一根羽枝是一天/);
  assert.equal(story().lead.note, "");
});

test("只有画了十二个月的小柱子,才解释小柱子", () => {
  assert.match(story().tools.note, /十二根小柱子/);
  assert.equal(story({}, { format: "image" }).tools.note, "");
  const [first] = reviewOf().months.filter((month) => month.tokens > 0);
  assert.equal(story({ months: reviewOf().months.map((month) => (month === first || month.month === first.month ? month : { ...month, tokens: 0 })) }).tools.note, "");
});

test("图例从早到晚列出图上有的颜色,灰色排最后;只有一种颜色时没有图例", () => {
  const model = (name, tone) => ({ name, tone, monthly: monthly(4, 5), ...usage(5) });
  const models = [model("late", 4), model("early", 1), model("unseen", 2), model("grey", OTHER_TONE), model("", OTHER_TONE)];
  const days = (...tones) => tones.map((tone, index) => ({ date: `2026-05-0${index + 1}`, tone, ...usage(5) }));
  assert.deepEqual(legend(reviewOf({ models, days: days(1, OTHER_TONE, 4) })), [
    { name: "early", tone: 1 }, { name: "late", tone: 4 }, { name: "其余的模型", tone: OTHER_TONE }]);
  assert.deepEqual(legend(reviewOf({ models, days: days(1, 4) })).map((item) => item.name), ["early", "late"]);
  assert.deepEqual(legend(reviewOf({ models, days: days(4, 4) })), []);
});
