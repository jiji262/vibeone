import test from "node:test";
import assert from "node:assert/strict";
import {
  MODEL_TEST_COST_NOTICE_KEY,
  MODEL_TEST_COST_NOTICE_THRESHOLD,
  dismissModelTestCostNotice,
  modelTestCostStorage,
  needsModelTestCostConfirm,
} from "../src/state/modelTestCost.js";

// 批量测速的费用确认（C20）：达到 10 个模型才问；选了「不再提示」就不再问；存储坏了也不打断测速。
function memoryStorage(initial = {}) {
  const data = { ...initial };
  return {
    data,
    getItem: (key) => (key in data ? data[key] : null),
    setItem: (key, value) => { data[key] = String(value); },
  };
}

const brokenStorage = {
  getItem() { throw new Error("SecurityError"); },
  setItem() { throw new Error("QuotaExceededError"); },
};

test("键名与阈值固定", () => {
  assert.equal(MODEL_TEST_COST_NOTICE_KEY, "vibeone.modelTestCostNotice");
  assert.equal(MODEL_TEST_COST_NOTICE_THRESHOLD, 10);
});

test("少于 10 个模型不问，达到 10 个才问", () => {
  const storage = memoryStorage();
  assert.equal(needsModelTestCostConfirm(0, storage), false);
  assert.equal(needsModelTestCostConfirm(9, storage), false);
  assert.equal(needsModelTestCostConfirm(10, storage), true);
  assert.equal(needsModelTestCostConfirm(40, storage), true);
});

test("选过不再提示后不再问", () => {
  const storage = memoryStorage();
  dismissModelTestCostNotice(storage);
  assert.equal(storage.data[MODEL_TEST_COST_NOTICE_KEY], "dismissed");
  assert.equal(needsModelTestCostConfirm(40, storage), false);
});

test("其他取值不算已关闭提示", () => {
  assert.equal(needsModelTestCostConfirm(40, memoryStorage({ [MODEL_TEST_COST_NOTICE_KEY]: "1" })), true);
});

test("拿不到或读写抛错的存储：照常提示，写入失败不抛出", () => {
  assert.equal(needsModelTestCostConfirm(40, null), true);
  assert.equal(needsModelTestCostConfirm(40, brokenStorage), true);
  assert.doesNotThrow(() => dismissModelTestCostNotice(brokenStorage));
  assert.doesNotThrow(() => dismissModelTestCostNotice(null));
});

test("读 window.localStorage 本身抛错时返回 null", () => {
  const previous = globalThis.window;
  globalThis.window = Object.defineProperty({}, "localStorage", { get() { throw new Error("denied"); } });
  try {
    assert.equal(modelTestCostStorage(), null);
  } finally {
    globalThis.window = previous;
  }
});
