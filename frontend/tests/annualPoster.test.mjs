import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { posterContent, posterLabel } from "../src/state/annualPoster.js";
import { SHEETS } from "../src/state/annualSections.js";
import { POSTER_THEMES } from "../src/utils/annualPoster/palette.js";
import { BAND_SIZE, drawBand, drawPoster, heroHeight, POSTER_FIGURES, POSTER_SIZE, REPO_AREA } from "../src/utils/annualPoster/poster.js";
import { CODE_RUNS, REPO_LABEL } from "../src/utils/annualPoster/repoCode.js";
import { RINGS } from "../src/utils/annualPoster/rings.js";
import { BRAND_BOX, BRAND_PATHS } from "../src/utils/brandMark.js";

globalThis.Path2D = class { constructor(d) { this.d = d; } };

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

test("图上的合计画在画布里,读屏软件读不到,所以图的名字里要带上;关掉费用后不提金额", () => {
  assert.equal(posterLabel(REVIEW, { showCost: true, locale: "zh-CN" }), "2026 年度回顾分享图：1,235 亿 token，$23,456+");
  assert.equal(posterLabel(REVIEW, { showCost: false, locale: "zh-CN" }), "2026 年度回顾分享图：1,235 亿 token");
});

test("传给画布的说明都是普通字符串,打包后的译文对象不会漏进去", () => {
  for (const note of content().notes) assert.equal(typeof note, "string");
});

test("token 一词跟随界面语言", () => {
  assert.equal(content().tokenWord, "token");
  assert.equal(content({ locale: "en-US" }).tokenWord, "tokens");
  assert.deepEqual(content({ locale: "en-US" }).tokens, ["123.5", "B"]);
});

// 每个字多宽(占字号的比例),由浏览器里量出的平均值略微放宽:英文 0.40–0.44,俄文 0.51–0.53,中日文 1。
const CJK = /[\u3000-\u9fff\uff00-\uffef]/;
const CYRILLIC = /[\u0400-\u04ff]/;
const glyphWidth = (glyph) => (CJK.test(glyph) ? 1 : CYRILLIC.test(glyph) ? 0.53 : 0.45);
const widthOf = (text, size) => [...text].reduce((sum, glyph) => sum + glyphWidth(glyph), 0) * size;

// 记录文字、色块和整条路径的画布。文字和路径带着当时的位移和缩放(图上没有旋转)。
function recorder() {
  const [texts, blocks, shapes, saved] = [[], [], [], []];
  let at = { x: 0, y: 0, scale: 1 };
  const noop = () => {};
  const sizeOf = () => Number(/(\d+(?:\.\d+)?)px/.exec(context.font)[1]);
  const context = {
    font: "", textAlign: "left",
    measureText: (text) => ({ width: widthOf(text, sizeOf()) }),
    fillText(text, x, y) {
      const { width } = context.measureText(text);
      const left = { left: x, center: x - width / 2, right: x - width }[context.textAlign];
      texts.push({ text, left, right: left + width, y, size: sizeOf(), at });
    },
    fillRect: (...block) => { blocks.push([...block, context.fillStyle]); },
    createLinearGradient: () => ({ addColorStop: noop }),
    fill: (path) => { if (path) shapes.push({ d: path.d, color: context.fillStyle, at }); },
    save: () => saved.push(at),
    restore: () => { at = saved.pop(); },
    translate: (x, y) => { at = { ...at, x: at.x + x * at.scale, y: at.y + y * at.scale }; },
    scale: (scale) => { at = { ...at, scale: at.scale * scale }; },
  };
  for (const name of ["strokeText", "beginPath", "moveTo", "lineTo", "arcTo", "closePath", "stroke"]) context[name] = noop;
  return { canvas: { getContext: () => context }, texts, blocks, shapes };
}

function draw(poster, options) {
  const { canvas, ...drawn } = recorder();
  drawPoster(canvas, poster, options);
  return { canvas, ...drawn };
}

const LOCALES = ["zh-CN", "en-US", "ja-JP", "ru-RU"];
const messages = Object.fromEntries(LOCALES.map((locale) => [locale, JSON.parse(readFileSync(new URL(`../src/i18n/locales/${locale}.json`, import.meta.url), "utf8"))]));
const translated = (source, locale) => messages[locale][createHash("sha256").update(source).digest("hex").slice(0, 16)];
const inLocale = (locale, options, review) => {
  const poster = content({ locale, ...options }, review);
  return { ...poster, notes: poster.notes.map((note) => translated(note, locale)) };
};

test("四种语言、两种图案、有没有费用,每个字都在左右边距以内,说明不碰右边的链接,也不缩到看不清", () => {
  const MARGIN = 60;
  const SLACK = 6;
  const SMALLEST_NOTE = 21;
  const single = { ...REVIEW, days: days(9) };
  for (const locale of LOCALES) for (const figure of POSTER_FIGURES) for (const showCost of [true, false]) for (const review of [REVIEW, single]) {
    const poster = inLocale(locale, { figure, showCost }, review);
    const { texts } = draw(poster);
    const outside = texts.filter(({ left, right }) => left < MARGIN - SLACK || right > POSTER_SIZE.width - MARGIN + SLACK);
    assert.deepEqual(outside, [], `${locale} ${figure}`);
    const notes = poster.notes.map((note) => texts.find(({ text }) => text === note));
    const rights = ["VibeOne", REPO_LABEL].map((label) => texts.find(({ text }) => text === label));
    notes.forEach((note, line) => assert.ok(note.right < rights[line].left, `${locale} 第 ${line + 1} 行说明碰到了右边: ${note.text}`));
    assert.equal(notes[0].size, notes[1].size, "两行说明字号相同");
    assert.ok(notes[0].size >= SMALLEST_NOTE, `${locale} ${figure} 的说明缩到了 ${notes[0].size.toFixed(1)}`);
  }
});

test("二维码完整画在标出的仓库区域里,点是整像素,深色底上垫着浅色", () => {
  const area = { left: REPO_AREA.left * POSTER_SIZE.width, top: REPO_AREA.top * POSTER_SIZE.height };
  Object.assign(area, { right: area.left + REPO_AREA.width * POSTER_SIZE.width, bottom: area.top + REPO_AREA.height * POSTER_SIZE.height });
  for (const theme of ["day", "night"]) {
    const { blocks, texts } = draw(content({ theme }));
    const code = blocks.filter((block) => block.at(-1) === POSTER_THEMES[theme].code).slice(-CODE_RUNS.length);
    assert.equal(code.length, CODE_RUNS.length);
    for (const [x, y, width, height] of code) {
      assert.ok([x, y, width, height].every(Number.isInteger), `${theme} ${[x, y, width, height]}`);
      assert.ok(x >= area.left && y >= area.top && x + width <= area.right && y + height <= area.bottom);
    }
    const link = texts.find(({ text }) => text === REPO_LABEL);
    assert.ok(link.left >= area.left && link.y <= area.bottom, "链接文字也在可点区域里");
  }
  assert.ok(POSTER_THEMES.night.plate && !POSTER_THEMES.day.plate);
});

test("品牌标志画在名字左边:不碰名字,不压说明,也没出标出的仓库区域", () => {
  for (const theme of ["day", "night"]) for (const locale of LOCALES) {
    const poster = inLocale(locale, { theme });
    const { shapes, texts } = draw(poster);
    assert.deepEqual(shapes.map(({ d }) => d), [BRAND_PATHS.one, BRAND_PATHS.near, BRAND_PATHS.far]);
    const colors = shapes.map(({ color }) => color);
    assert.ok(colors.every((color) => /^(#|rgba\()/.test(color)) && new Set(colors).size === colors.length, `三笔各有各的颜色: ${colors}`);
    const [{ at }] = shapes;
    const mark = { left: at.x + BRAND_BOX.x * at.scale, top: at.y + BRAND_BOX.y * at.scale };
    Object.assign(mark, { right: mark.left + BRAND_BOX.width * at.scale, bottom: mark.top + BRAND_BOX.height * at.scale });
    const [name, link, note] = ["VibeOne", REPO_LABEL, poster.notes[0]].map((label) => texts.find(({ text }) => text === label));
    assert.ok(note.right < mark.left && mark.right < name.left, `${theme} ${locale}`);
    assert.ok(mark.left >= REPO_AREA.left * POSTER_SIZE.width && mark.top >= REPO_AREA.top * POSTER_SIZE.height, "整块都能点开仓库");
    assert.ok(mark.top < name.y && mark.bottom < link.y - link.size * 0.7, "和名字同一行,不碰下面的链接");
  }
});

test("报告开头用的图案没有页脚,数字都画在裁剪线以上;放大时画布跟着放大", () => {
  for (const figure of POSTER_FIGURES) for (const showCost of [true, false]) {
    const { canvas, texts, shapes } = draw(content({ figure, showCost }), { footer: false, scale: 1.5 });
    assert.deepEqual([canvas.width, canvas.height], [POSTER_SIZE.width * 1.5, heroHeight(figure) * 1.5]);
    assert.ok(!texts.some(({ text }) => text === REPO_LABEL));
    assert.equal(shapes.length, 0, "品牌标志只在页脚里");
    const lowest = Math.max(...texts.map(({ y, size }) => y + size * 0.25));
    assert.ok(lowest <= heroHeight(figure), `${figure} 的数字画到了 ${lowest}`);
  }
});

test("横幅是年轮正中的一条:数字都在圆孔里、上下留着空;重画时大小不变", () => {
  const MARGIN = 30;
  const VISIBLE = 400; // 横幅高 200px,宽窗口里按一半大小显示
  const middle = BAND_SIZE.height / 2;
  const hole = RINGS.hole * RINGS.radius;
  const center = BAND_SIZE.width / 2;
  assert.ok(BAND_SIZE.width / 2 > RINGS.radius, "最外圈也画得下");
  for (const locale of LOCALES) for (const showCost of [true, false]) {
    const { canvas, texts } = recorder();
    for (let round = 0; round < 2; round += 1) drawBand(canvas, content({ locale, showCost, theme: "night" }));
    assert.deepEqual([canvas.width, canvas.height], [BAND_SIZE.width, BAND_SIZE.height]);
    const [first] = texts;
    for (const { text, left, right, y, size, at } of texts.slice(0, texts.length / 2)) {
      assert.deepEqual(at, first.at);
      assert.ok(left + at.x >= center - hole && right + at.x <= center + hole, `${locale} 「${text}」压到了圈上`);
      const [top, bottom] = [y + at.y - size * 0.7, y + at.y + size * 0.12];
      assert.ok(top >= middle - VISIBLE / 2 + MARGIN && bottom <= middle + VISIBLE / 2 - MARGIN, `${locale} 「${text}」贴到了边上`);
    }
    assert.equal(texts.some(({ text }) => text.includes("$")), showCost);
    assert.ok(!texts.some(({ text }) => text === "2026" || text === REPO_LABEL), "只有合计,没有年份和页脚");
  }
});

test("报告的底色就是分享图的底色,接起来看不出缝", () => {
  const css = readFileSync(new URL("../src/style/global.css", import.meta.url), "utf8");
  const [day, night] = [...css.matchAll(/--atr-canvas: [\d ]+; \/\* (#[0-9A-F]{6}) \*\//g)].map((match) => match[1]);
  assert.deepEqual([POSTER_THEMES.day.background, POSTER_THEMES.night.background], [day, night]);
});

test("成品的像素数正好是 Go 侧保存前核对的,页面上排版的大小与样式一致", () => {
  const go = readFileSync(new URL("../../internal/bridge/usage_annual.go", import.meta.url), "utf8");
  const sizeOf = (name) => new RegExp(`${name}\\s*=\\s*image\\.Pt\\((\\d+), (\\d+)\\)`).exec(go).slice(1).map(Number);
  const { image, pdf } = SHEETS;
  assert.deepEqual(sizeOf("annualPosterSize"), [POSTER_SIZE.width, POSTER_SIZE.height]);
  assert.equal(image.width * image.scale, sizeOf("annualPosterSize")[0]);
  assert.deepEqual([Math.round(pdf.width * pdf.scale), Math.round(pdf.height * pdf.scale)], sizeOf("annualPageSize"));
  const css = readFileSync(new URL("../src/components/usage/annual/annualReport.css", import.meta.url), "utf8");
  const ruleOf = (selector) => new RegExp(`\\${selector} \\{([^}]*)\\}`).exec(css)[1];
  assert.match(ruleOf(".ar-image"), new RegExp(`\\bwidth: ${image.width}px`));
  assert.match(ruleOf(".ar-pdf"), new RegExp(`\\bwidth: ${pdf.width}px;\\s*height: ${pdf.height}px`));
});
