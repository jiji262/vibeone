import test from "node:test";
import assert from "node:assert/strict";
import {
  autoLimitsHint,
  autoTokenPlaceholder,
  buildCapabilityMap,
  capabilityKey,
  capabilityQueries,
  contextLabel,
} from "../src/state/modelCapabilities.js";

// C21：留空的上下文窗口 / 最大输出显示 Go 侧按 Cursor 路径算出的自动值与来源。
// 数值只来自 ResolveModelCapabilities，这里不复制能力表；拿不到结果时一律回落到改动前的「默认」。

const exactView = {
  effectiveContextWindow: 200000, effectiveMaxOutput: 8192,
  contextSource: "exact", maxOutputSource: "exact", matchedKey: "claude-3-5-sonnet-20241022",
};
const familyView = {
  effectiveContextWindow: 400000, effectiveMaxOutput: 128000,
  contextSource: "family", maxOutputSource: "family", matchedKey: "gpt-5",
};
const defaultView = {
  effectiveContextWindow: 200000, effectiveMaxOutput: 65536,
  contextSource: "runtime_default", maxOutputSource: "runtime_default",
};

test("占位：拿不到解析结果时保持改动前的「默认」", () => {
  assert.equal(autoTokenPlaceholder(null, "context"), "默认");
  assert.equal(autoTokenPlaceholder(undefined, "maxOutput"), "默认");
});

test("占位：写出自动值（来源放在下方说明里，避免半宽输入框截断）", () => {
  assert.equal(autoTokenPlaceholder(exactView, "context"), "自动 · 200K");
  assert.equal(autoTokenPlaceholder(exactView, "maxOutput"), "自动 · 8K");
  assert.equal(autoTokenPlaceholder(familyView, "context"), "自动 · 400K");
  assert.equal(autoTokenPlaceholder(defaultView, "maxOutput"), "自动 · 66K");
});

test("占位：来源是用户填写、未知或数值缺失时不冒充自动值", () => {
  assert.equal(autoTokenPlaceholder({ ...familyView, contextSource: "user" }, "context"), "默认");
  assert.equal(autoTokenPlaceholder({ ...familyView, contextSource: "" }, "context"), "默认");
  assert.equal(autoTokenPlaceholder({ ...familyView, effectiveContextWindow: 0 }, "context"), "默认");
});

test("说明：按来源写出自动值从哪来", () => {
  assert.equal(autoLimitsHint(null), "");
  assert.equal(autoLimitsHint(exactView), "自动取值（官方表）：上下文 200K · 最大输出 8K");
  assert.equal(autoLimitsHint(familyView), "自动取值（按 gpt-5 族推断）：上下文 400K · 最大输出 128K");
  assert.equal(autoLimitsHint({ ...familyView, matchedKey: "claude-opus-" }),
    "自动取值（按 claude-opus 族推断）：上下文 400K · 最大输出 128K");
  assert.equal(autoLimitsHint(defaultView), "自动取值（未收录，用默认值）：上下文 200K · 最大输出 66K");
});

test("说明：两项来源不同就分别标注；没有任何自动值时不显示", () => {
  const mixed = { ...familyView, effectiveMaxOutput: 65536, maxOutputSource: "runtime_default" };
  assert.equal(autoLimitsHint(mixed), "自动取值：上下文 400K（按 gpt-5 族推断）· 最大输出 66K（未收录，用默认值）");
  assert.equal(autoLimitsHint({ ...familyView, contextSource: "user", maxOutputSource: "user" }), "");
});

test("模型页上下文：手填值照旧显示，留空时有自动值才换成数字", () => {
  assert.equal(contextLabel(128000, null), "128K", "手填值与改动前一致");
  assert.equal(contextLabel(128000, familyView), "128K", "手填值优先，不被自动值覆盖");
  assert.equal(contextLabel(0, null), "默认", "没拿到解析结果时与改动前一致");
  assert.equal(contextLabel(0, familyView), "400K");
  assert.equal(contextLabel(0, { ...familyView, contextSource: "user" }), "默认");
});

test("查询只带 type 与 modelID（只问自动值），按 type+modelID 去重并跳过空 ID", () => {
  const queries = capabilityQueries([
    { type: "openai", modelID: "gpt-5.6-sol" },
    { type: "openai", modelID: " gpt-5.6-sol " },
    { type: "anthropic", modelID: "gpt-5.6-sol" },
    { type: "openai", modelID: "  " },
    null,
  ]);
  assert.deepEqual(queries, [
    { type: "openai", modelID: "gpt-5.6-sol" },
    { type: "anthropic", modelID: "gpt-5.6-sol" },
  ]);
});

test("结果按下标对回查询，键与 capabilityKey 一致；长度不符时整批丢弃", () => {
  const queries = [{ type: "openai", modelID: "gpt-5.6-sol" }, { type: "anthropic", modelID: "glm-4.6" }];
  const map = buildCapabilityMap(queries, [familyView, defaultView]);
  assert.equal(map.get(capabilityKey("openai", " gpt-5.6-sol")), familyView);
  assert.equal(map.get(capabilityKey("anthropic", "glm-4.6")), defaultView);
  assert.equal(buildCapabilityMap(queries, [familyView]).size, 0);
  assert.equal(buildCapabilityMap(queries, null).size, 0);
});
