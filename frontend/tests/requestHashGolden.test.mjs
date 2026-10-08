import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册,所以用动态 import。
const { buildModelAdapterTestRequestHash } = await import("../src/state/appState.js");

const golden = JSON.parse(
  readFileSync(new URL("../../internal/client/testdata/request_hash_golden.json", import.meta.url), "utf8"),
);

test("测速哈希与 Go 端黄金值一致", () => {
  for (const testCase of golden.cases) {
    assert.equal(buildModelAdapterTestRequestHash(testCase.adapter), testCase.hash, testCase.name);
  }
});
