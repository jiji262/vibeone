import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  computeDiscoveryDiff,
  DISCOVERY_ALL,
  DISCOVERY_MISSING,
  DISCOVERY_NEW,
  discoveryMark,
  filterByDiscovery,
  MANY_ENABLED_MODELS,
  mergeDiscoveredModels,
  modelsExcept,
  setModelsEnabled,
  tierReferencedModels,
  tierReferenceLabel,
} from "../src/state/providerDraft.js";

// 渠道抽屉的模型草稿（C22）：合并、差异标记、批量启停都是纯函数，抽屉只负责接线。
const drawerPath = fileURLToPath(new URL("../src/components/providers/ProviderDrawer.vue", import.meta.url));
const rowPath = fileURLToPath(new URL("../src/components/providers/ProviderModelRow.vue", import.meta.url));
const filterPath = fileURLToPath(new URL("../src/components/providers/ProviderModelFilter.vue", import.meta.url));
const batchPath = fileURLToPath(new URL("../src/components/providers/ProviderModelBatch.vue", import.meta.url));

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

function ids(models) {
  return models.map((model) => model.modelID);
}

test("拉取失败、返回空列表、首次拉取、列表没变化时都不打标", () => {
  const models = [fakeModel("a", "a")];
  assert.equal(computeDiscoveryDiff(models, []), null, "返回空列表不打标");
  assert.equal(computeDiscoveryDiff([], [{ id: "a" }]), null, "草稿原本为空时全是新的，打标没有信息量");
  assert.equal(computeDiscoveryDiff(models, [{ id: "a" }]), null, "与草稿一致时不打标");
});

test("差异按 model ID 计算：上游多出的是新发现，草稿里有而上游没返回的是本次未返回", () => {
  const manual = { ...fakeModel("manual", "manual"), enabled: true };
  const diff = computeDiscoveryDiff([fakeModel("a", "a"), manual], [{ id: "a" }, { id: "b" }, { id: "b" }]);
  assert.deepEqual([...diff.added], ["b"]);
  assert.deepEqual([...diff.missing], ["manual"]);
  assert.equal(discoveryMark(diff, "b"), DISCOVERY_NEW);
  assert.equal(discoveryMark(diff, "manual"), DISCOVERY_MISSING);
  assert.equal(discoveryMark(diff, "a"), "");
  assert.equal(discoveryMark(null, "b"), "", "没有差异时任何模型都不带标记");
});

test("筛选只在有差异时生效；全部或无差异时原样返回同一个数组", () => {
  const models = [fakeModel("a", "a"), fakeModel("b", "b"), fakeModel("gone", "gone")];
  const diff = { added: new Set(["b"]), missing: new Set(["gone"]) };
  assert.equal(filterByDiscovery(models, null, DISCOVERY_NEW), models, "没有差异时忽略残留的筛选值");
  assert.equal(filterByDiscovery(models, diff, DISCOVERY_ALL), models);
  assert.deepEqual(ids(filterByDiscovery(models, diff, DISCOVERY_NEW)), ["b"]);
  assert.deepEqual(ids(filterByDiscovery(models, diff, DISCOVERY_MISSING)), ["gone"]);
});

test("抽屉在合并前算差异，失败或换协议时清空，打开抽屉时复位", () => {
  const source = readFileSync(drawerPath, "utf8");
  const discover = functionBlock(source, "async function handleDiscoverModels(");
  const resetAt = discover.indexOf("resetDiscoveryDiff();");
  const awaitAt = discover.indexOf("await discoverProviderModels(draft)");
  const diffAt = discover.indexOf("const diff = computeDiscoveryDiff(draft.models, options);");
  const mergeAt = discover.indexOf("draft.models = mergeDiscoveredModels(");
  const assignAt = discover.indexOf("discoveryDiff.value = diff;");
  assert.ok(resetAt >= 0 && resetAt < awaitAt, "每次拉取先清掉上一次的标记，失败时就不会留着旧标记");
  assert.ok(diffAt > awaitAt && diffAt < mergeAt, "差异必须以合并前的草稿为基准");
  assert.ok(assignAt > mergeAt && assignAt < discover.indexOf("} catch"), "只有拉取成功才写入差异");
  assert.match(functionBlock(source, "function resetDiscoveryDiff("), /discoveryDiff\.value = null;\s*discoveryFilter\.value = DISCOVERY_ALL;/);
  assert.match(functionBlock(source, "function resetDraft("), /resetDiscoveryDiff\(\);/);
  assert.match(functionBlock(source, "function handleProviderTypeChange("), /resetDiscoveryDiff\(\);/);
});

test("模型行按差异带标记，列表经差异筛选，筛选控件挂在搜索框下", () => {
  const source = readFileSync(drawerPath, "utf8");
  assert.match(source, /:mark="discoveryMark\(discoveryDiff, model\.modelID\)"/);
  assert.match(source, /filterByDiscovery\(searchedModels\.value, discoveryDiff\.value, discoveryFilter\.value\)/);
  assert.match(source, /<ProviderModelFilter v-model="discoveryFilter" :diff="discoveryDiff" \/>/);
  const row = readFileSync(rowPath, "utf8");
  assert.match(row, /mark: \{ type: String, default: "" \}/, "mark 是可选 prop，默认不显示任何标记");
  assert.match(row, /<Badge v-if="mark"/);
  const filter = readFileSync(filterPath, "utf8");
  assert.match(filter, /<div v-if="diff"/, "没有差异时筛选控件不出现");
});

test("手工添加模型后筛选回到「全部」，刚加的模型不会被筛掉", () => {
  const models = [fakeModel("a", "a"), fakeModel("b", "b"), fakeModel("manual", "manual")];
  const diff = { added: new Set(["b"]), missing: new Set() };
  assert.deepEqual(ids(filterByDiscovery(models, diff, DISCOVERY_NEW)), ["b"], "拉取后手工加的模型不在差异里，非「全部」筛选会把它筛掉");
  const add = functionBlock(readFileSync(drawerPath, "utf8"), "function addManualModel(");
  assert.match(add, /manualModelID\.value = "";\s*searchQuery\.value = "";\s*discoveryFilter\.value = DISCOVERY_ALL;\s*$/,
    "与清空搜索词同理：加完要能在列表里看到；没有差异时筛选本来就是「全部」，正常路径不变");
});

test("模型行原有结构不变：勾选与调参按钮照旧", () => {
  const row = readFileSync(rowPath, "utf8");
  assert.match(row, /:aria-label="model\.enabled \? '取消启用' : '启用'"/);
  assert.match(row, /<div v-if="expanded && model\.enabled"/);
});

test("批量启停只改传入的当前列表，列表外的模型不动", () => {
  const models = [fakeModel("a", "a"), fakeModel("b", "b"), { ...fakeModel("gone", "gone"), enabled: false }];
  const diff = { added: new Set(), missing: new Set(["gone"]) };
  setModelsEnabled(filterByDiscovery(models, diff, DISCOVERY_MISSING), true);
  assert.deepEqual(models.map((model) => model.enabled), [true, true, true]);
  setModelsEnabled(models.filter((model) => model.modelID !== "a"), false);
  assert.deepEqual(models.map((model) => model.enabled), [true, false, false]);
});

function makeClients() {
  return {
    "claude-code": {
      enabled: true,
      primaryProviderId: "p1",
      tierOverrides: {
        sonnet: { providerId: "p1", modelId: "m1" },
        // 两个渠道常有同名模型：指向其他渠道的同名 model ID 不能算成本渠道的引用。
        opus: { providerId: "p2", modelId: "m1" },
        haiku: { providerId: "p1", modelId: "off" },
        fable: { providerId: "p1", modelId: "hidden" },
      },
    },
    codex: { enabled: false, tierOverrides: { main: { providerId: "p1", modelId: "m3" } } },
  };
}

test("停用前识别出被启用中的档位覆写引用、且仍启用的当前列表模型", () => {
  const models = [fakeModel("m1", "m1"), fakeModel("m3", "m3"), { ...fakeModel("off", "off"), enabled: false }];
  const refs = tierReferencedModels(makeClients(), "p1", models);
  assert.deepEqual(refs, [{ clientID: "claude-code", tier: "sonnet", modelID: "m1" }],
    "停用中的 codex 绑定、指向其他渠道的档位、已停用的模型、当前列表外的模型都不算");
  assert.equal(tierReferenceLabel(refs[0]), "Claude Code · sonnet → m1");
  assert.deepEqual(tierReferencedModels(makeClients(), "p2", models), [{ clientID: "claude-code", tier: "opus", modelID: "m1" }],
    "同一份列表换成 p2 的视角，只认指向 p2 的档位");
  assert.deepEqual(tierReferencedModels(makeClients(), "", models), [], "新渠道还没有 ID，不可能被引用");
  assert.deepEqual(tierReferencedModels(undefined, "p1", models), []);
});

test("保留被引用的模型时只停用其余模型", () => {
  const models = [fakeModel("m1", "m1"), fakeModel("m4", "m4")];
  const rest = modelsExcept(models, [{ clientID: "claude-code", tier: "sonnet", modelID: "m1" }]);
  assert.deepEqual(ids(rest), ["m4"]);
});

test("批量组件只拿抽屉的当前列表；停用先查档位引用，有引用就停下来等用户选", () => {
  const drawer = readFileSync(drawerPath, "utf8");
  assert.match(drawer, /<ProviderModelBatch\s+:models="visibleModels"/);
  assert.match(drawer, /@disabled="collapseDisabledExpand"/, "批量停用后收起已停用模型的调参面板");
  const batch = readFileSync(batchPath, "utf8");
  const disableAll = functionBlock(batch, "function disableAll(");
  const refsAt = disableAll.indexOf("tierReferencedModels(appState.clients, props.providerId, props.models)");
  const stopAt = disableAll.indexOf("return;");
  const applyAt = disableAll.indexOf("disableModels(props.models)");
  assert.ok(refsAt >= 0 && stopAt > refsAt && applyAt > stopAt, "有引用时必须先 return，不能直接停用");
  assert.match(functionBlock(batch, "function disableRest("), /disableModels\(modelsExcept\(props\.models, kept\)\)/);
});

test("批量启用后启用数超过 30 才提示 Cursor 模型列表会变长", () => {
  assert.equal(MANY_ENABLED_MODELS, 30);
  const batch = readFileSync(batchPath, "utf8");
  assert.match(batch, /enabledByBatch\.value && props\.enabledCount > MANY_ENABLED_MODELS/);
  assert.match(functionBlock(batch, "function enableAll("), /setModelsEnabled\(props\.models, true\);\s*enabledByBatch\.value = true;/);
});
