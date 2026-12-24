import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { buttonsByText, clickButton, mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件与 appState 的解析注册，所以用动态 import。
const { defineComponent, h, nextTick, reactive, shallowRef } = await import("vue");
const { appState, createEmptyProviderModel } = await import("../src/state/appState.js");
const { default: ProviderModelBatch } = await import("../src/components/providers/ProviderModelBatch.vue");

// 批量启停（C22）的交互行为：挂载组件、点按钮、看模型状态与提示，源码正则测不到的都在这里钉住。
const REFERENCE_LABEL = "Claude Code · sonnet → m1";

function makeModels(modelIDs) {
  return reactive(modelIDs.map((modelID) => createEmptyProviderModel(modelID, modelID)));
}

function enabledFlags(models) {
  return models.map((model) => model.enabled);
}

function useClients(sonnetTarget) {
  appState.clients = {
    "claude-code": { enabled: true, primaryProviderId: "p1", tierOverrides: sonnetTarget ? { sonnet: sonnetTarget } : {} },
    codex: { enabled: false, tierOverrides: {} },
  };
}

// 外层组件把当前列表放进 shallowRef：换列表就是换 props.models 的引用，与抽屉里 visibleModels 重新计算一致。
function mountBatch(models) {
  const current = shallowRef(models);
  const events = { disabled: 0 };
  const Host = defineComponent({
    render: () => h(ProviderModelBatch, {
      models: current.value,
      providerId: "p1",
      enabledCount: current.value.filter((model) => model.enabled).length,
      onDisabled: () => { events.disabled += 1; },
    }),
  });
  return { ...mount(Host), current, events };
}

async function click(root, label) {
  clickButton(root, label);
  await nextTick();
}

test("停用时有档位引用就先停下来列出引用，确认后只停用其余", async () => {
  useClients({ providerId: "p1", modelId: "m1" });
  const models = makeModels(["m1", "m2"]);
  const { root, events, unmount } = mountBatch(models);
  await click(root, "停用当前列表");
  assert.deepEqual(enabledFlags(models), [true, true], "确认前一个都不停用");
  assert.match(textOf(root), new RegExp(REFERENCE_LABEL));
  assert.equal(events.disabled, 0);
  await click(root, "保留这些，停用其余");
  assert.deepEqual(enabledFlags(models), [true, false]);
  assert.equal(events.disabled, 1);
  assert.doesNotMatch(textOf(root), new RegExp(REFERENCE_LABEL));
  unmount();
});

test("取消待确认的停用不改动任何模型", async () => {
  useClients({ providerId: "p1", modelId: "m1" });
  const models = makeModels(["m1", "m2"]);
  const { root, events, unmount } = mountBatch(models);
  await click(root, "停用当前列表");
  await click(root, "取消");
  assert.deepEqual(enabledFlags(models), [true, true]);
  assert.equal(events.disabled, 0);
  assert.doesNotMatch(textOf(root), new RegExp(REFERENCE_LABEL));
  unmount();
});

test("当前列表换了（换搜索词、换筛选、重新拉取），待确认的停用作废", async () => {
  useClients({ providerId: "p1", modelId: "m1" });
  const { root, current, unmount } = mountBatch(makeModels(["m1", "m2"]));
  await click(root, "停用当前列表");
  assert.equal(buttonsByText(root, "保留这些，停用其余").length, 1);
  const next = makeModels(["m1", "m3"]);
  current.value = next;
  await nextTick();
  assert.equal(buttonsByText(root, "保留这些，停用其余").length, 0, "旧列表的确认块不能留着，否则会按新列表停用");
  assert.doesNotMatch(textOf(root), new RegExp(REFERENCE_LABEL));
  assert.deepEqual(enabledFlags(next), [true, true]);
  unmount();
});

test("没有档位引用时直接停用当前列表", async () => {
  useClients(null);
  const models = makeModels(["m1", "m2"]);
  const { root, events, unmount } = mountBatch(models);
  await click(root, "停用当前列表");
  assert.deepEqual(enabledFlags(models), [false, false]);
  assert.equal(events.disabled, 1);
  unmount();
});

test("批量启用后启用数超过 30 才提示 Grok Build 模型列表会变长", async () => {
  useClients(null);
  const hint = /Grok Build 的模型列表会跟着变长/;
  const few = mountBatch(makeModels(Array.from({ length: 30 }, (_, index) => `few-${index}`)));
  await click(few.root, "启用当前列表");
  assert.doesNotMatch(textOf(few.root), hint, "正好 30 个不提示");
  few.unmount();
  const many = mountBatch(makeModels(Array.from({ length: 31 }, (_, index) => `many-${index}`)));
  assert.doesNotMatch(textOf(many.root), hint, "没点批量启用就不提示");
  await click(many.root, "启用当前列表");
  assert.match(textOf(many.root), /已启用 31 个模型，Grok Build 的模型列表会跟着变长。/);
  many.unmount();
});
