import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { reportDocument, themeTokens } from "../src/utils/annualReportFile.js";

const CSS = ".ar{color:rgb(var(--atr-ink-1))}.ar b{color:rgb(var(--atr-ink))}.ar i{background:rgb(var(--atr-ink) / 0.2)}";
const page = (options = {}) => reportDocument({
  title: "2026 年度回顾", lang: "zh-CN", css: CSS, tokens: "--atr-ink:1 2 3;", body: "<article class=\"ar\">正文</article>", dark: false, ...options,
});

test("只把样式用到的颜色变量写进文件,每个一次", () => {
  const asked = [];
  const text = themeTokens(CSS, (name) => { asked.push(name); return " 1 2 3 "; });
  assert.deepEqual(asked, ["--atr-ink-1", "--atr-ink"]);
  assert.equal(text, "--atr-ink-1:1 2 3;--atr-ink:1 2 3;");
});

test("存下的网页自成一体:没有脚本,不许联网,样式和颜色都在里面", () => {
  const html = page();
  assert.match(html, /^<!doctype html>/);
  assert.match(html, /default-src 'none'; img-src data:; style-src 'unsafe-inline'/);
  assert.doesNotMatch(html, /<script|<link|https?:|url\(/i);
  assert.match(html, /:root\{color-scheme:light;--atr-ink:1 2 3;\}/);
  assert.ok(html.includes(CSS));
  assert.ok(html.includes("<article class=\"ar\">正文</article>"));
});

test("开头与 Go 侧保存前核对的一样:对不上就存不下来", () => {
  const goSource = readFileSync(new URL("../../internal/bridge/usage_annual.go", import.meta.url), "utf8");
  const [, ...parts] = /annualReportHead = regexp\.MustCompile\(`([^`]+)` \+\s+`([^`]+)`\)/.exec(goSource);
  const head = new RegExp(parts.join(""));
  for (const lang of ["zh-CN", "en-US", "ja-JP", "ru-RU"]) assert.match(page({ lang }), head);
  assert.doesNotMatch(page().replace("'none'", "*"), head);
});

test("标题与语言会转义,不会变成标签", () => {
  const html = page({ title: "<img src=x>&\"", lang: "\"><b>" });
  assert.ok(html.includes("<title>&lt;img src=x&gt;&amp;&quot;</title>"));
  assert.ok(html.includes("<html lang=\"&quot;&gt;&lt;b&gt;\">"));
});

test("Vue 留下的注释占位不进文件", () => {
  assert.doesNotMatch(page({ body: "<p>甲</p><!--v-if--><!----><p>乙</p>" }), /<!--/);
});

test("夜幕主题按深色保存", () => {
  assert.match(page({ dark: true }), /color-scheme:dark/);
});
