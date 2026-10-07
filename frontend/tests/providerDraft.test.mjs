import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { mergeDiscoveredModels } from "../src/state/providerDraft.js";

// 渠道抽屉的模型草稿（C22）：合并、差异标记、批量启停都是纯函数，抽屉只负责接线。
const drawerPath = fileURLToPath(new URL("../src/components/providers/ProviderDrawer.vue", import.meta.url));

// 与 createEmptyProviderModel 同形的最小工厂：新模型默认启用，由合并逻辑改成不启用。
function fakeModel(modelID, displayName) {
  return { id: "", modelID, displayName, tooltipData: displayName, enabled: true, contextWindowTokens: 0 };
}

function functionBlock(source, signature) {
  const start = source.indexOf(signature);
  assert.ok(start >= 0, `未找到 ${signature}`);
  const end = source.indexOf("\n}\n", start);
  assert.ok(end > start, `${signature} 未正常闭合`);
  return source.slice(start, end);
}

test("合并后本次未返回的模型原样保留：启用状态、参数与对象本身都不变", () => {
  const kept = { id: "m-b", modelID: "b", displayName: "B 自定义", tooltipData: "B", enabled: true, contextWindowTokens: 200000 };
  const snapshot = structuredClone(kept);
  const next = mergeDiscoveredModels([fakeModel("a", "a"), kept], [{ id: "a" }, { id: "c", displayName: "C" }], fakeModel);
  assert.deepEqual(next.map((model) => model.modelID), ["a", "c", "b"], "上游顺序在前，缺失的模型按原顺序跟在后面");
  assert.equal(next[2], kept, "缺失的模型必须是原对象，不能被重建或丢弃");
  assert.deepEqual(next[2], snapshot, "缺失的模型字段一个都不能变");
});

test("合并时已有模型保留配置，只补空的显示名与提示；新模型默认不启用", () => {
  const existing = { ...fakeModel("a", ""), tooltipData: "", enabled: false, contextWindowTokens: 4096 };
  const next = mergeDiscoveredModels([existing], [{ id: "a", displayName: "Model A" }, { id: "n" }], fakeModel);
  assert.deepEqual(next[0], { ...existing, displayName: "Model A", tooltipData: "Model A" });
  assert.notEqual(next[0], existing, "已有模型生成新对象，与原实现一致");
  assert.deepEqual(next[1], { ...fakeModel("n", "n"), enabled: false });
});

test("合并不修改传入的模型数组", () => {
  const models = [fakeModel("a", "a")];
  mergeDiscoveredModels(models, [{ id: "b" }], fakeModel);
  assert.deepEqual(models.map((model) => model.modelID), ["a"]);
});

test("抽屉改用共享的合并纯函数，不再保留自己的副本", () => {
  const source = readFileSync(drawerPath, "utf8");
  assert.doesNotMatch(source, /function mergeDiscoveredModels\(/);
  assert.match(
    functionBlock(source, "async function handleDiscoverModels("),
    /draft\.models = mergeDiscoveredModels\(draft\.models, options, createEmptyProviderModel\);/,
  );
});
