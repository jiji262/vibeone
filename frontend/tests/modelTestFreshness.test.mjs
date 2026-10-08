import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import {
  MODEL_TEST_STALE_AFTER_MS,
  modelTestAgeText,
  modelTestStaleLabel,
  modelTestStaleReason,
} from "../src/state/modelTestFreshness.js";
import { buildProviderModelTestViews } from "../src/state/modelTestViews.js";

// appState.js 经 Vite 别名引入依赖,别名钩子注册之后才能解析,所以用动态 import。
const { buildModelAdapterTestRequestHash, flattenProvidersToModelAdapters } = await import("../src/state/appState.js");

// 测速结果跨重启保留后（C20），旧结果要能一眼看出来：测于多久前、是否较旧。
const NOW = Date.parse("2026-10-08T12:00:00Z");
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

function ago(ms) {
  return new Date(NOW - ms).toISOString();
}

function result(overrides = {}) {
  return { status: "success", requestHash: "h", testedAt: ago(MINUTE), ...overrides };
}

test("测于文案按分钟、小时、天取整", () => {
  assert.equal(modelTestAgeText(ago(30_000), NOW), "刚刚测试");
  assert.equal(modelTestAgeText(ago(5 * MINUTE), NOW), "测于 5 分钟前");
  assert.equal(modelTestAgeText(ago(59 * MINUTE), NOW), "测于 59 分钟前");
  assert.equal(modelTestAgeText(ago(3 * HOUR + 10 * MINUTE), NOW), "测于 3 小时前");
  assert.equal(modelTestAgeText(ago(2 * DAY + HOUR), NOW), "测于 2 天前");
});

test("时间读不懂时不显示，时钟回拨按刚刚处理", () => {
  for (const testedAt of ["", "yesterday", undefined, null]) {
    assert.equal(modelTestAgeText(testedAt, NOW), "");
  }
  assert.equal(modelTestAgeText(ago(-5 * MINUTE), NOW), "刚刚测试");
});

test("超过 7 天才算较旧", () => {
  assert.equal(MODEL_TEST_STALE_AFTER_MS, 7 * DAY);
  assert.equal(modelTestStaleReason(result({ testedAt: ago(7 * DAY) }), NOW), "");
  assert.equal(modelTestStaleReason(result({ testedAt: ago(7 * DAY + 1) }), NOW), "age");
});

test("过期只看时间；非终态、空结果、时间读不懂都不标记", () => {
  assert.equal(modelTestStaleReason(result({ requestHash: "" }), NOW), "");
  assert.equal(modelTestStaleReason(result({ status: "error", testedAt: ago(8 * DAY) }), NOW), "age");
  assert.equal(modelTestStaleReason(result({ status: "running", testedAt: ago(8 * DAY) }), NOW), "");
  assert.equal(modelTestStaleReason(result({ testedAt: "yesterday" }), NOW), "");
  assert.equal(modelTestStaleReason(null, NOW), "");
});

test("标记文案由枚举映射，只有「结果较旧」一种，不显示时返回空串", () => {
  assert.equal(modelTestStaleLabel("age"), "结果较旧");
  assert.equal(modelTestStaleLabel("config"), "");
  assert.equal(modelTestStaleLabel(""), "");
  assert.equal(modelTestStaleLabel("unknown"), "");
});

// C20 设计第 3 点：匹配按 requestHash，配置改动后自然回到「待检测」。
// 用模型页的真实接线（flattenProvidersToModelAdapters 产出的行 id 恒为空），结果按 Go 的渠道 ID 存。
test("模型页接线：改了进 hash 的参数后行回到待检测，不会带着旧结果显示", () => {
  const provider = { id: "p", type: "openai", baseURL: "https://api.example.test/v1", apiKey: "k", models: [{ modelID: "gpt-x", reasoningEffort: "medium" }] };
  const wiring = { toAdapters: (item) => flattenProvidersToModelAdapters([item]), getRequestHash: buildModelAdapterTestRequestHash };
  const [adapter] = flattenProvidersToModelAdapters([provider]);
  const stored = { adapterID: "ch-go", requestHash: buildModelAdapterTestRequestHash(adapter), status: "success", testedAt: ago(MINUTE) };
  const testResults = { "ch-go": stored };

  const [before] = buildProviderModelTestViews([provider], { ...wiring, testResults });
  assert.equal(before.rows[0].status, "success");
  assert.equal(before.rows[0].result, stored);

  const changed = { ...provider, models: [{ modelID: "gpt-x", reasoningEffort: "high" }] };
  const [after] = buildProviderModelTestViews([changed], { ...wiring, testResults });
  assert.equal(after.rows[0].adapter.id, "", "模型页的行没有渠道 ID，只能按 hash 匹配");
  assert.equal(after.rows[0].status, "idle");
  assert.equal(after.rows[0].result, null);
});
