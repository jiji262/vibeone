import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件与 appState 的解析注册，所以用动态 import。
const { nextTick, reactive } = await import("vue");
const { createEmptyProviderModel } = await import("../src/state/appState.js");
const { default: ProviderModelRow } = await import("../src/components/providers/ProviderModelRow.vue");
const { default: Select } = await import("../src/components/ui/Select.vue");

// C21：调参面板里「上下文窗口 / 最大输出」留空时显示自动值与来源；没传解析结果时与改动前逐字一致。
const CURSOR_ONLY_NOTE = "自动值只用于 Grok Build；Claude Code、Codex 经本机中继时不按它封顶。";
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
  return { ...mount(ProviderModelRow, { providerType: "openai", expanded: true, ...props, model }), model };
}

function findNode(node, predicate) {
  if (predicate(node)) return node;
  for (const child of node.children) {
    const found = findNode(child, predicate);
    if (found) return found;
  }
  return null;
}

function selectComponents(vnode, found = []) {
  if (vnode?.component?.type === Select) found.push(vnode.component);
  if (Array.isArray(vnode?.children)) {
    for (const child of vnode.children) selectComponents(child, found);
  }
  return found;
}

test("没传解析结果：两个输入框占位仍是「默认」，也没有新增说明", () => {
  const { root, unmount } = mountRow({});
  assert.deepEqual(tokenInputs(root).map((input) => input.props.placeholder), ["默认", "默认"]);
  assert.doesNotMatch(textOf(root), /自动取值|只用于 Grok Build/);
  unmount();
});

test("有解析结果：占位写自动值，下方写来源并注明只对 Grok Build 成立", () => {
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

for (const providerType of ["openai", "anthropic"]) {
  test(`${providerType} dropdown selections update the model draft`, async (t) => {
    const { root, model, unmount } = mountRow({ providerType });
    t.after(unmount);
    const selects = selectComponents(root._vnode.component.subTree);
    assert.equal(selects.length, providerType === "openai" ? 3 : 1);
    for (const select of selects) assert.equal(select.props.disabled, false);
    selects[0].emit("update:modelValue", "xhigh");
    const effortKey = providerType === "anthropic" ? "anthropicThinkingEffort" : "reasoningEffort";
    assert.equal(model[effortKey], "xhigh");
    if (providerType === "openai") {
      selects[1].emit("update:modelValue", "/v1/chat/completions");
      selects[2].emit("update:modelValue", "off");
      assert.equal(model.openAIEndpoint, "/v1/chat/completions");
      assert.equal(model.promptCacheMode, "off");
    }
    await nextTick();
    assert.equal(selects[0].props.modelValue, "xhigh");
  });

  test(`${providerType} display name and extra JSON controls remain editable`, async (t) => {
    const { root, model, unmount } = mountRow({ providerType });
    t.after(unmount);
    const name = findNode(root, (node) => node.tag === "input" && !node.props.inputmode);
    assert.ok(!name.props.disabled && !name.props.readonly);
    name.props["onUpdate:modelValue"]("edited-model-name");
    assert.equal(model.displayName, "edited-model-name");

    const toggle = findNode(root, (node) => node.props.role === "switch");
    assert.equal(toggle.props.disabled, false);
    toggle.props.onClick();
    await nextTick();
    const prefix = providerType === "anthropic" ? "anthropic" : "openAI";
    assert.equal(model[`${prefix}ExtraParamsEnabled`], true);
    const textarea = findNode(root, (node) => node.tag === "textarea");
    const json = '{"temperature":0.5}';
    textarea.props.onInput({ target: { value: json } });
    await nextTick();
    assert.equal(model[`${prefix}ExtraParamsJSON`], json);
    assert.equal(textarea.props.value, json);
    toggle.props.onClick();
    await nextTick();
    assert.equal(model[`${prefix}ExtraParamsEnabled`], false);
    assert.equal(findNode(root, (node) => node.tag === "textarea"), null);
  });

  test(`${providerType} token inputs remain editable and can be cleared back to automatic limits`, async (t) => {
    const { root, model, unmount } = mountRow({ providerType, autoLimits: familyLimits });
    t.after(unmount);
    const [context, maxOutput] = tokenInputs(root);
    for (const input of [context, maxOutput]) {
      assert.ok(!input.props.disabled && !input.props.readonly);
    }
    context.props.onInput({ target: { value: "128000" } });
    maxOutput.props.onInput({ target: { value: "8192" } });
    await nextTick();
    assert.equal(model.contextWindowTokens, 128000);
    const maxKey = providerType === "anthropic" ? "anthropicMaxTokens" : "maxCompletionTokens";
    assert.equal(model[maxKey], 8192);
    assert.deepEqual(tokenInputs(root).map((input) => input.props.value), ["128000", "8192"]);

    context.props.onInput({ target: { value: "" } });
    maxOutput.props.onInput({ target: { value: "" } });
    await nextTick();
    assert.equal(model.contextWindowTokens, 0);
    assert.equal(model[maxKey], 0);
    assert.deepEqual(tokenInputs(root).map((input) => input.props.value), ["", ""]);
  });
}
