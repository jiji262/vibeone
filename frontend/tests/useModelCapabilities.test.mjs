import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

// 加载钩子必须先于组件与 composable 的解析注册，所以用动态 import。
const { defineComponent, h, reactive } = await import("vue");
const { useModelCapabilities } = await import("../src/composables/useModelCapabilities.js");

// C21：抽屉与模型页批量向 Go 要留空时的自动值。这里钉住去抖、去重、失败回落与过期结果丢弃。
const DEBOUNCE_MS = 200;
const familyView = { effectiveContextWindow: 400000, effectiveMaxOutput: 128000, contextSource: "family", maxOutputSource: "family", matchedKey: "gpt-5" };

function mountWith(models, resolver) {
  const state = {};
  const Host = defineComponent({
    setup() {
      state.capabilities = useModelCapabilities(() => models.map((model) => ({ type: model.type, modelID: model.modelID })), resolver);
      return () => h("div");
    },
  });
  return { ...mount(Host), state };
}

// flush 让 watch 回调与 Promise 链跑完；setImmediate 不在 mock 范围内，可以放心等。
const flush = () => new Promise((resolve) => setImmediate(resolve));

async function settle(t, ms = DEBOUNCE_MS) {
  await flush();
  t.mock.timers.tick(ms);
  await flush();
}

test("去抖后发一次去重后的查询，结果按 type+modelID 取回", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const calls = [];
  const models = reactive([{ type: "openai", modelID: "gpt-5.6-sol", contextWindowTokens: 0 }, { type: "openai", modelID: "gpt-5.6-sol" }]);
  const { state, unmount } = mountWith(models, async (queries) => { calls.push(queries); return [familyView]; });
  assert.equal(calls.length, 0, "去抖期内不发请求");
  await settle(t);
  assert.deepEqual(calls, [[{ type: "openai", modelID: "gpt-5.6-sol" }]]);
  assert.equal(state.capabilities.limitsFor("openai", "gpt-5.6-sol"), familyView);
  assert.equal(state.capabilities.limitsFor("anthropic", "gpt-5.6-sol"), null);
  models[0].contextWindowTokens = 128000;
  await settle(t);
  assert.equal(calls.length, 1, "只改调参数值不重发：查询只看 type 与 modelID");
  unmount();
});

test("调用失败时保持空表，界面回落到「默认」", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const models = reactive([{ type: "anthropic", modelID: "glm-4.6" }]);
  const { state, unmount } = mountWith(models, async () => { throw new Error("bridge down"); });
  await settle(t);
  assert.equal(state.capabilities.limitsFor("anthropic", "glm-4.6"), null);
  unmount();
});

test("列表在请求途中又变了：先到的旧结果被丢弃，只采用最后一次", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const pending = [];
  const models = reactive([{ type: "openai", modelID: "gpt-4.1" }]);
  const resolver = (queries) => new Promise((resolve) => pending.push({ queries, resolve }));
  const { state, unmount } = mountWith(models, resolver);
  await settle(t);
  models.push({ type: "openai", modelID: "gpt-5.6-sol" });
  await settle(t);
  assert.equal(pending.length, 2);
  pending[1].resolve([{ ...familyView, matchedKey: "gpt-4.1" }, familyView]);
  await settle(t, 0);
  pending[0].resolve([{ contextSource: "stale" }]);
  await settle(t, 0);
  assert.equal(state.capabilities.limitsFor("openai", "gpt-4.1").matchedKey, "gpt-4.1");
  assert.equal(state.capabilities.limitsFor("openai", "gpt-5.6-sol"), familyView);
  unmount();
});
