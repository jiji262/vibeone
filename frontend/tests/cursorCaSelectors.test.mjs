import test from "node:test";
import assert from "node:assert/strict";
import { cursorCaCardModel } from "../src/state/cursorCaSelectors.js";

// status.state 是后端 DeriveCursorCAState 算好随结构体下发的字段(见
// internal/client/cursor_ca.go)。cursorCaCardModel 只做「state -> 展示模型」的映射，
// 不重新从 supported/trusted/orphans 派生 state —— 所以每个 fixture 都显式带上
// 与其场景对应的 state，其余字段仅用于 detail 文案（如残留证书计数）。

test("未安装时主动作是安装", () => {
  const model = cursorCaCardModel({ state: "untrusted", supported: true, trusted: false });
  assert.equal(model.state, "untrusted");
  assert.equal(model.primaryAction, "install");
  assert.equal(model.canRemove, false);
});

test("已安装且有孤儿时主动作是重新安装，且可移除", () => {
  const model = cursorCaCardModel({ state: "needs_attention", supported: true, trusted: true, orphans: ["AA"] });
  assert.equal(model.state, "needs_attention");
  assert.equal(model.primaryAction, "reinstall");
  assert.equal(model.canRemove, true);
});

test("正常态没有主动作但可移除", () => {
  const model = cursorCaCardModel({ state: "ok", supported: true, trusted: true });
  assert.equal(model.state, "ok");
  assert.equal(model.primaryAction, null);
  assert.equal(model.canRemove, true);
});

test("不支持的平台既不能装也不能移除", () => {
  const model = cursorCaCardModel({ state: "unsupported", supported: false });
  assert.equal(model.state, "unsupported");
  assert.equal(model.primaryAction, null);
  assert.equal(model.canRemove, false);
});

test("探测失败可重试", () => {
  const model = cursorCaCardModel({ state: "error", supported: true, probeFailed: true });
  assert.equal(model.state, "error");
  assert.equal(model.primaryAction, "retry");
});

test("state 缺失时兜底为 unsupported，不重新派生", () => {
  const model = cursorCaCardModel({ supported: true, trusted: false });
  assert.equal(model.state, "unsupported");
});
