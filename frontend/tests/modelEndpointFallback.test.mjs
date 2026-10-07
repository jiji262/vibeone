import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { buttonsByText, clickButton, mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件与 appState 的解析注册，所以用动态 import。
const { nextTick } = await import("vue");
const { appState, createEmptyProvider, createEmptyProviderModel, flattenProvidersToModelAdapters, normalizeProvider } =
  await import("../src/state/appState.js");
const { default: ModelEndpointFallback } = await import("../src/components/providers/ModelEndpointFallback.vue");

// C18：测速失败行里的「改用 /v1/chat/completions 并重测」入口，只在 404/405 等条件满足时出现。
const SWITCH_LABEL = "改用 /v1/chat/completions 并重测";

function makeRow(httpStatus) {
  const provider = normalizeProvider({
    ...createEmptyProvider(), id: "p1", displayName: "Relay", type: "openai",
    baseURL: "https://api.example.test/v1", apiKey: "sk-test", models: [createEmptyProviderModel("m1", "m1")],
  });
  const [adapter] = flattenProvidersToModelAdapters([provider]);
  return { provider, row: { adapter, result: { status: "error", httpStatus }, running: false } };
}

function mountFallback({ httpStatus = 404, busy = false, retest = async () => {} } = {}) {
  const { provider, row } = makeRow(httpStatus);
  return { provider, ...mount(ModelEndpointFallback, { provider, row, busy, retest }) };
}

test("上游 404 时显示改用按钮与渠道标识会变的提示", () => {
  const { root, unmount } = mountFallback();
  assert.equal(buttonsByText(root, SWITCH_LABEL).length, 1);
  const text = textOf(root);
  assert.match(text, /渠道标识会变/);
  assert.match(text, /最近一次使用的渠道/);
  assert.match(text, /web_search/);
  unmount();
});

test("其他失败（如 401）不显示任何内容，失败行与改动前一致", () => {
  const { root, unmount } = mountFallback({ httpStatus: 401 });
  assert.equal(textOf(root).trim(), "");
  assert.equal(buttonsByText(root, SWITCH_LABEL).length, 0);
  unmount();
});

test("正在测试时按钮禁用", () => {
  const { root, unmount } = mountFallback({ busy: true });
  assert.equal(buttonsByText(root, SWITCH_LABEL)[0].props.disabled, true);
  unmount();
});

test("渠道已不在列表里时点击只提示失败，不保存也不重测", async () => {
  appState.providers = [];
  let retested = 0;
  const { root, unmount } = mountFallback({ retest: async () => { retested += 1; } });
  clickButton(root, SWITCH_LABEL);
  await new Promise((resolve) => setTimeout(resolve, 0));
  await nextTick();
  assert.match(textOf(root), /改用失败：渠道或模型已不在列表里/);
  assert.equal(retested, 0);
  unmount();
});

test("模型页在失败行的原始响应区之前挂载改用入口，并复用单模型重测", async () => {
  const { readFileSync } = await import("node:fs");
  const source = readFileSync(new URL("../src/views/Models.vue", import.meta.url), "utf8");
  const mountAt = source.indexOf('<ModelEndpointFallback :provider="provider" :row="row" :busy="row.running || batchTesting" :retest="(adapter) => handleRetestOne({ adapter })" />');
  assert.ok(mountAt > source.indexOf('<div v-if="row.status === \'error\'"'), "入口应在失败块里");
  assert.ok(mountAt < source.indexOf('<div :id="errorDetailID(row)"'), "入口应在原始响应区之前");
});
