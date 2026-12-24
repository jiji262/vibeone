import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { BRAND_PATHS } from "../src/utils/brandMark.js";

// 标记曾在几处各抄一份坐标,换图标时容易漏掉。现在都由 build/logo/build_logo.py 一次生成,这里核对没有哪份单独改过。
test("应用图标、侧栏图标和分享图用的是同一份图形", () => {
  for (const file of ["../../build/logo/vibeone-icon.svg", "../src/assets/brand/vibeone-icon.svg"]) {
    const svg = readFileSync(new URL(file, import.meta.url), "utf8");
    const paths = [...svg.matchAll(/ d="([^"]+)" fill="#/g)].map(([, d]) => d);
    assert.deepEqual(paths, Object.values(BRAND_PATHS), `${file} 与 brandMark.js 不一致,请重跑 build_logo.py`);
  }
});
