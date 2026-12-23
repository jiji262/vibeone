import test from "node:test";
import assert from "node:assert/strict";
import { posterContent } from "../src/state/annualPoster.js";
import { drawPoster, POSTER_FIGURES, POSTER_SIZE } from "../src/utils/annualPoster/poster.js";

const DAY_MS = 86_400_000;
const days = (count) => Array.from({ length: count }, (_, index) => ({
  date: new Date(Date.UTC(2026, 0, 1) + index * DAY_MS).toISOString().slice(0, 10), tokens: index + 1, tone: index < 90 ? 3 : 4,
}));
const REVIEW = {
  year: 2026, days: days(200),
  totals: { tokens: 123_456_789_012, cost: { microUsd: 23_456_800_000, pricedCalls: 9, totalCalls: 10 } },
};
const content = (options = {}, review = REVIEW) => posterContent(review, { figure: "rings", theme: "day", showCost: true, locale: "zh-CN", ...options });

test("分享图只有年份、token、费用和两行小字", () => {
  const poster = content();
  assert.deepEqual(Object.keys(poster).sort(), ["cost", "days", "figure", "notes", "theme", "tokenWord", "tokens", "year"]);
  assert.deepEqual(poster.tokens, ["1,235", "亿"]);
  assert.equal(poster.cost, "$23,456+");
  assert.equal(poster.notes.length, 2);
  assert.match(poster.notes[1], /公开价/);
});

test("关掉费用后,图上既没有金额,也不再提价格", () => {
  const poster = content({ showCost: false });
  assert.equal(poster.cost, "");
  assert.doesNotMatch(poster.notes.join(""), /价|金额|费用|\$/);
});

test("一分钱都没算出来时,和关掉费用一样不提价格", () => {
  const free = { ...REVIEW, totals: { tokens: 5, cost: { microUsd: 0, pricedCalls: 0, totalCalls: 3 } } };
  assert.deepEqual(content({}, free).notes, content({ showCost: false }, free).notes);
});

test("第一行说明跟着图种走;全年只有一种颜色时不解释颜色", () => {
  const first = (figure, review) => content({ figure }, review).notes[0];
  const single = { ...REVIEW, days: days(9) };
  assert.match(first("rings", REVIEW), /^一圈是一天.*颜色是当月用得最多的模型$/);
  assert.match(first("feather", REVIEW), /^一根羽枝是一天.*颜色是当月用得最多的模型$/);
  assert.doesNotMatch(first("rings", single), /颜色/);
  assert.doesNotMatch(first("feather", single), /颜色/);
});

test("传给画布的说明都是普通字符串,打包后的译文对象不会漏进去", () => {
  for (const note of content().notes) assert.equal(typeof note, "string");
});

test("token 一词跟随界面语言", () => {
  assert.equal(content().tokenWord, "token");
  assert.equal(content({ locale: "en-US" }).tokenWord, "tokens");
  assert.deepEqual(content({ locale: "en-US" }).tokens, ["123.5", "B"]);
});

// 只记录文字的画布:字宽按「字数 × 字号 × 0.6」估,够看出有没有越界。
function textRecorder() {
  const drawn = [];
  const noop = () => {};
  const context = {
    font: "", textAlign: "left",
    measureText: (text) => ({ width: [...text].length * Number(/(\d+(?:\.\d+)?)px/.exec(context.font)[1]) * 0.6 }),
    fillText(text, x) {
      const { width } = context.measureText(text);
      const left = { left: x, center: x - width / 2, right: x - width }[context.textAlign];
      drawn.push({ text, left, right: left + width });
    },
    createLinearGradient: () => ({ addColorStop: noop }),
  };
  for (const name of ["fillRect", "strokeText", "beginPath", "moveTo", "lineTo", "closePath", "fill", "stroke", "save", "restore", "translate", "scale"]) context[name] = noop;
  return { canvas: { getContext: () => context }, drawn };
}

test("四种语言、两种图案、有没有费用,每个字都在左右边距以内", () => {
  const MARGIN = 60;
  const SLACK = 6;
  for (const locale of ["zh-CN", "en-US", "ja-JP", "ru-RU"]) for (const figure of POSTER_FIGURES) for (const showCost of [true, false]) {
    const { canvas, drawn } = textRecorder();
    drawPoster(canvas, content({ locale, figure, showCost }));
    assert.ok(drawn.length > 10);
    const outside = drawn.filter(({ left, right }) => left < MARGIN - SLACK || right > POSTER_SIZE.width - MARGIN + SLACK);
    assert.deepEqual(outside, [], `${locale} ${figure}`);
  }
});
