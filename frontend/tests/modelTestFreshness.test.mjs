import test from "node:test";
import assert from "node:assert/strict";
import {
  MODEL_TEST_STALE_AFTER_MS,
  modelTestAgeText,
  modelTestStaleLabel,
  modelTestStaleReason,
} from "../src/state/modelTestFreshness.js";
import { buildProviderModelTestViews } from "../src/state/modelTestViews.js";

// 测速结果跨重启保留后（C20），旧结果要能一眼看出来：测于多久前、是否较旧、配置是否已改。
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
  assert.equal(modelTestStaleReason(result({ testedAt: ago(7 * DAY) }), "h", NOW), "");
  assert.equal(modelTestStaleReason(result({ testedAt: ago(7 * DAY + 1) }), "h", NOW), "age");
});

test("配置改动（hash 不一致）优先于时间判定", () => {
  assert.equal(modelTestStaleReason(result(), "other", NOW), "config");
  assert.equal(modelTestStaleReason(result({ testedAt: ago(30 * DAY) }), "other", NOW), "config");
});

test("缺少任一侧 hash 时只看时间；非终态与空结果不标记", () => {
  assert.equal(modelTestStaleReason(result({ requestHash: "" }), "h", NOW), "");
  assert.equal(modelTestStaleReason(result(), "", NOW), "");
  assert.equal(modelTestStaleReason(result({ requestHash: "", testedAt: ago(8 * DAY) }), "h", NOW), "age");
  assert.equal(modelTestStaleReason(result({ status: "running" }), "other", NOW), "");
  assert.equal(modelTestStaleReason(null, "h", NOW), "");
});

test("标记文案由枚举映射，不显示时返回空串", () => {
  assert.equal(modelTestStaleLabel("config"), "配置已改动");
  assert.equal(modelTestStaleLabel("age"), "结果较旧");
  assert.equal(modelTestStaleLabel(""), "");
  assert.equal(modelTestStaleLabel("unknown"), "");
});

test("hash 不一致时显示为过期：按 id 命中的旧结果所在行带出当前 hash", () => {
  const adapter = { id: "ch", modelID: "m", displayName: "m", requestHash: "new" };
  const stored = { adapterID: "ch", requestHash: "old", status: "success", testedAt: ago(MINUTE) };
  const [view] = buildProviderModelTestViews([{ id: "p", adapters: [adapter] }], {
    toAdapters: (provider) => provider.adapters,
    getRequestHash: (item) => item.requestHash,
    testResults: { ch: stored },
  });
  const [row] = view.rows;
  assert.equal(row.requestHash, "new");
  assert.equal(row.status, "success", "状态照旧显示，只多一个过期标记");
  assert.equal(modelTestStaleReason(row.result, row.requestHash, NOW), "config");
});
