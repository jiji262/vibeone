import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";

// locale key = sha256(zh-CN 源串)[0:16](见 plugins/static-i18n-plugin.js)。
// 任何含品牌名的中文源串一改，key 就变——条目必须在四个 locale 文件里同步搬到新 id，
// 否则 resolveMessage 落空，英日俄用户看到编译进包的中文字面量。本文件把这条钉住。
const LOCALES = ["zh-CN", "en-US", "ja-JP", "ru-RU"];

function readJSON(relativePath) {
  return JSON.parse(readFileSync(new URL(relativePath, import.meta.url), "utf8"));
}

const messages = Object.fromEntries(
  LOCALES.map((locale) => [locale, readJSON(`../src/i18n/locales/${locale}.json`)]),
);
const catalog = readJSON("../src/i18n/generated/catalog.json").entries;

test("四个 locale 的 id 集合与生成 catalog 完全一致", () => {
  const catalogIDs = Object.keys(catalog).sort();
  for (const locale of LOCALES) {
    assert.deepEqual(Object.keys(messages[locale]).sort(), catalogIDs, `${locale} id 集合漂移`);
  }
});

test("没有空译文(空串 = 条目搬迁时漏了该语言)", () => {
  for (const locale of LOCALES) {
    const empty = Object.keys(messages[locale]).filter((id) => messages[locale][id] === "");
    assert.deepEqual(empty, [], `${locale} 有未翻译条目`);
  }
});

test("zh-CN 译文即 catalog 源串,即 id 的哈希原像", () => {
  for (const [id, entry] of Object.entries(catalog)) {
    assert.equal(messages["zh-CN"][id], entry.source, `${id} 源串与 catalog 不一致`);
  }
});

// id 的定义就是 sha256(源串)[0:16](hashMessageID,见 plugins/static-i18n-plugin.js)。
// 上面几条只钉住「四个 locale 与 catalog 的 id 集合一致」,改中文源串时若把
// source 和译文一起改却沿用旧 id,前面全绿而运行时 resolveMessage 会落空。
test("每条 catalog 条目的 id 等于 sha256(源串) 前 16 位", () => {
  for (const [id, entry] of Object.entries(catalog)) {
    const expected = createHash("sha256").update(entry.source).digest("hex").slice(0, 16);
    assert.equal(id, expected, `${id} 与源串哈希不符,翻译会被孤儿化`);
  }
});

test("四种语言统一显示 Grok Build，保留真实服务域名", () => {
  for (const [id, source] of Object.entries(messages["zh-CN"])) {
    for (const locale of LOCALES) {
      const text = messages[locale][id];
      const key = locale + " " + id;
      assert.doesNotMatch(text, /Cursor|CURSOR/, key);
      if (source.includes("Grok Build")) assert.match(text, /Grok Build/, key);
      if (source.includes("Grok\u00a0Build")) assert.match(text, /Grok\u00a0Build/, key);
      if (source.includes("*.cursor.sh")) assert.ok(text.includes("*.cursor.sh"), key);
    }
  }
});
