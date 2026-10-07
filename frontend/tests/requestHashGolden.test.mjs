import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import "./wailsSetup.mjs";

// appState.js 经 Vite 别名引入依赖,Node 下需把别名映射回真实目录(与 vite.config.js 的 resolve.alias 一致)。
const VITE_ALIASES = [
  ["@/", new URL("../src/", import.meta.url)],
  ["@bindings/", new URL("../bindings/", import.meta.url)],
];

registerHooks({
  resolve(specifier, context, nextResolve) {
    const alias = VITE_ALIASES.find(([prefix]) => specifier.startsWith(prefix));
    if (!alias) {
      return nextResolve(specifier, context);
    }
    const target = new URL(specifier.slice(alias[0].length), alias[1]).href;
    return nextResolve(target.endsWith(".js") ? target : `${target}.js`, context);
  },
});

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
