import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件与 appState 的解析注册，所以用动态 import。
const { reactive } = await import("vue");
const { createEmptyProviderModel } = await import("../src/state/appState.js");
const { default: ProviderModelRow } = await import("../src/components/providers/ProviderModelRow.vue");

// C21：调参面板里「上下文窗口 / 最大输出」留空时显示自动值与来源；没传解析结果时与改动前逐字一致。
const CURSOR_ONLY_NOTE = "自动值只用于 Cursor；Claude Code、Codex 经本机中继时不按它封顶。";
const familyLimits = {
  effectiveContextWindow: 400000, effectiveMaxOutput: 128000,
  contextSource: "family", maxOutputSource: "family", matchedKey: "gpt-5",
};

function tokenInputs(node, found = []) {
  if (node.tag === "input" && node.props.inputmode === "numeric") found.push(node);
  for (const child of node.children) tokenInputs(child, found);
  return found;
}

function mountRow(props) {
  const model = reactive({ ...createEmptyProviderModel("gpt-5.6-sol", "gpt-5.6-sol"), enabled: true, ...props.model });
  return mount(ProviderModelRow, { providerType: "openai", expanded: true, ...props, model });
}

test("没传解析结果：两个输入框占位仍是「默认」，也没有新增说明", () => {
  const { root, unmount } = mountRow({});
  assert.deepEqual(tokenInputs(root).map((input) => input.props.placeholder), ["默认", "默认"]);
  assert.doesNotMatch(textOf(root), /自动取值|只用于 Cursor/);
  unmount();
});

test("有解析结果：占位写自动值，下方写来源并注明只对 Cursor 成立", () => {
  const { root, unmount } = mountRow({ autoLimits: familyLimits });
  assert.deepEqual(tokenInputs(root).map((input) => input.props.placeholder), ["自动 · 400K", "自动 · 128K"]);
  const text = textOf(root);
  assert.match(text, /自动取值（按 gpt-5 族推断）：上下文 400K · 最大输出 128K/);
  assert.ok(text.includes(CURSOR_ONLY_NOTE), text);
  unmount();
});

test("手填的值照旧显示在输入框里，不被自动值替换", () => {
  const { root, unmount } = mountRow({ autoLimits: familyLimits, model: { contextWindowTokens: 128000, maxCompletionTokens: 4096 } });
  assert.deepEqual(tokenInputs(root).map((input) => input.props.value), ["128000", "4096"]);
  unmount();
});
