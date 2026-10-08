import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";
import { readFileSync } from "node:fs";

// 加载钩子必须先于组件与 composable 的解析注册，所以用动态 import。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { useModelTestCostConfirm } = await import("../src/composables/useModelTestCostConfirm.js");
const { default: ModelTestCostConfirm } = await import("../src/components/providers/ModelTestCostConfirm.vue");
const { MODEL_TEST_COST_NOTICE_KEY } = await import("../src/state/modelTestCost.js");

function useMemoryStorage() {
  const data = {};
  window.localStorage = {
    getItem: (key) => (key in data ? data[key] : null),
    setItem: (key, value) => { data[key] = String(value); },
  };
  return data;
}

test("打开时带上模型数，继续则放行且不记住", async () => {
  const data = useMemoryStorage();
  const dialog = useModelTestCostConfirm();
  const answer = dialog.confirm(12);
  assert.equal(dialog.visible.value, true);
  assert.equal(dialog.count.value, 12);
  dialog.settle(true);
  assert.equal(await answer, true);
  assert.equal(dialog.visible.value, false);
  assert.equal(data[MODEL_TEST_COST_NOTICE_KEY], undefined);
});

test("勾选不再提示并继续：记住选择", async () => {
  const data = useMemoryStorage();
  const dialog = useModelTestCostConfirm();
  const answer = dialog.confirm(12);
  dialog.dontAskAgain.value = true;
  dialog.settle(true);
  assert.equal(await answer, true);
  assert.equal(data[MODEL_TEST_COST_NOTICE_KEY], "dismissed");
});

test("勾选后取消：不测也不记住", async () => {
  const data = useMemoryStorage();
  const dialog = useModelTestCostConfirm();
  const answer = dialog.confirm(12);
  dialog.dontAskAgain.value = true;
  dialog.settle(false);
  assert.equal(await answer, false);
  assert.equal(data[MODEL_TEST_COST_NOTICE_KEY], undefined);
});

test("上一次还没答又被调用：上一次按取消结算，勾选状态重置", async () => {
  const data = useMemoryStorage();
  const dialog = useModelTestCostConfirm();
  const first = dialog.confirm(12);
  dialog.dontAskAgain.value = true;
  const second = dialog.confirm(15);
  assert.equal(await first, false);
  assert.equal(data[MODEL_TEST_COST_NOTICE_KEY], undefined);
  assert.equal(dialog.dontAskAgain.value, false);
  assert.equal(dialog.count.value, 15);
  assert.equal(dialog.visible.value, true);
  dialog.settle(true);
  assert.equal(await second, true);
});

test("确认框说明真实请求、计费与思考 token，并提供不再提示", async () => {
  const context = {};
  await renderToString(createSSRApp({ render: () => h(ModelTestCostConfirm) }), context);
  const html = context.teleports.body;
  for (const fragment of ["真实的生成请求", "按渠道正常计费", "思考 token", "不再提示", "继续测试", "type=\"checkbox\""]) {
    assert.ok(html.includes(fragment), `缺少「${fragment}」`);
  }
  const source = readFileSync(new URL("../src/components/providers/ModelTestCostConfirm.vue", import.meta.url), "utf8");
  assert.match(source, /@confirm="settle\(true\)"/);
  assert.match(source, /@cancel="settle\(false\)"/);
  assert.match(source, /@change="dontAskAgain = \$event\.target\.checked"/);
});

test("模型页只在「测试全部」与单渠道测试前确认，单模型重测不确认", () => {
  const source = readFileSync(new URL("../src/views/Models.vue", import.meta.url), "utf8");
  const body = (name) => {
    const start = source.indexOf(`async function ${name}(`);
    return source.slice(start, source.indexOf("\n}\n", start));
  };
  for (const name of ["handleTestAll", "handleTestProvider"]) {
    assert.match(body(name), /needsModelTestCostConfirm\(adapters\.length, modelTestCostStorage\(\)\)/, `${name} 缺少费用确认`);
  }
  assert.doesNotMatch(body("handleRetestOne"), /needsModelTestCostConfirm/);
  assert.match(source, /<ModelTestCostConfirm ref="costConfirm" \/>/);
});
