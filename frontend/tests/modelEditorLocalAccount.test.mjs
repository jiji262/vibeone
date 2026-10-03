import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  buildModelAdapterTestViewKey,
  buildProviderModelTestViews,
} from "../src/state/modelTestViews.js";

// finding #8:本机 Codex 账号(local-codex)Provider 的「Provider 类型」控件此前
// 未跟随 isLocalAccount 禁用,用户可切到 anthropic 构造一个前端校验放行、
// 后端必然拒绝(types.go: credentialSource=local-codex 时 type 必须为 openai)
// 的无效状态。仓库没有 Vue 组件挂载测试基础设施(无 @vue/test-utils/jsdom),
// 这里改为对源码做定向静态断言:直接锁定「Provider 类型」SegmentedControl
// 那个模板块,确认它绑定了 :disabled="isLocalAccount",而不是泛泛搜索整份
// 文件里是否出现过 isLocalAccount 字样。
// Provider 编辑从整页 ModelEditor.vue 改成了右侧抽屉 ProviderDrawer.vue,断言随之搬家。
const modelEditorPath = fileURLToPath(new URL("../src/components/providers/ProviderDrawer.vue", import.meta.url));
const providerModelRowPath = fileURLToPath(new URL("../src/components/providers/ProviderModelRow.vue", import.meta.url));
const appStatePath = fileURLToPath(new URL("../src/state/appState.js", import.meta.url));
const localAccountCardPath = fileURLToPath(new URL("../src/components/providers/LocalAccountCard.vue", import.meta.url));
const modelsPagePath = fileURLToPath(new URL("../src/views/Models.vue", import.meta.url));
const i18nCatalogPath = fileURLToPath(new URL("../src/i18n/generated/catalog.json", import.meta.url));
const localePaths = {
  "en-US": fileURLToPath(new URL("../src/i18n/locales/en-US.json", import.meta.url)),
  "ja-JP": fileURLToPath(new URL("../src/i18n/locales/ja-JP.json", import.meta.url)),
  "ru-RU": fileURLToPath(new URL("../src/i18n/locales/ru-RU.json", import.meta.url)),
};

function makeTestProvider() {
  return {
    id: "provider-test",
    adapters: ["error-model", "running-model", "success-model", "idle-model"].map((modelID) => ({
      id: "",
      displayName: modelID,
      modelID,
      requestHash: `${modelID}-hash`,
    })),
  };
}

function extractProviderTypeControlBlock(source) {
  const controlStart = source.indexOf("<SegmentedControl");
  assert.ok(controlStart >= 0, "未找到 SegmentedControl,ProviderDrawer.vue 结构可能已变化");
  assert.ok(source.indexOf('aria-label="Provider 类型"', controlStart) >= 0,
    "第一个 SegmentedControl 不是「Provider 类型」控件,断言锚点需要更新");
  const controlEnd = source.indexOf("/>", controlStart);
  assert.ok(controlEnd >= 0, "SegmentedControl 标签未正常闭合");
  return source.slice(controlStart, controlEnd);
}

test("Provider 类型 SegmentedControl 必须随 isLocalAccount 禁用", () => {
  const source = readFileSync(modelEditorPath, "utf8");
  const block = extractProviderTypeControlBlock(source);
  assert.match(
    block,
    /:disabled="isLocalAccount"/,
    "本机 Codex 账号只读态下,「Provider 类型」控件必须禁用,否则用户可切到后端拒绝的 type",
  );
});

test("Prompt Cache 与 Anthropic 图片策略在 Provider UI 中可覆盖", () => {
  const drawerSource = readFileSync(modelEditorPath, "utf8");
  const rowSource = readFileSync(providerModelRowPath, "utf8");
  assert.match(drawerSource, /v-model="draft\.anthropicImagePlacement"/);
  assert.match(drawerSource, /ANTHROPIC_IMAGE_PLACEMENT_RELOCATE/);
  assert.match(rowSource, /v-model="model\.promptCacheMode"/);
  assert.match(rowSource, /PROMPT_CACHE_MODE_HYBRID/);
});

test("Provider 类型切换清除不适用的缓存与额外参数草稿", () => {
  const source = readFileSync(modelEditorPath, "utf8");
  assert.match(source, /promptCacheMode: type === "openai"[^\n]+: ""/);
  assert.match(source, /reasoningEffort: type === "openai"[^\n]+: ""/);
  assert.match(source, /openAIExtraParamsEnabled: type === "openai"[^\n]+: false/);
  assert.match(source, /openAIExtraParamsJSON: type === "openai"[^\n]+: ""/);
  assert.match(source, /anthropicExtraParamsEnabled: type === "anthropic"[^\n]+: false/);
  assert.match(source, /anthropicExtraParamsJSON: type === "anthropic"[^\n]+: ""/);
  assert.match(source, /maxCompletionTokens: type === "openai"[^\n]+: 0/);
  assert.match(source, /anthropicMaxTokens: type === "anthropic"[^\n]+: 0/);
  assert.match(source, /thinkingBudgetTokens: type === "anthropic"[^\n]+: 0/);
  assert.match(source, /draft\.anthropicImagePlacement = type === "anthropic"[\s\S]+?: ""/);
});

test("Provider 权威配置完整投影缓存覆盖字段", () => {
  const source = readFileSync(appStatePath, "utf8");
  assert.match(source, /promptCacheMode: normalizedType === "openai"/);
  assert.match(source, /anthropicImagePlacement: provider\.anthropicImagePlacement/);
  assert.match(source, /normalizeModelAdapter\(\{\s+\.\.\.model,/);
});

test("本机账号卡片不检测或展示 Claude 订阅账号", () => {
  const source = readFileSync(localAccountCardPath, "utf8");
  assert.doesNotMatch(source, /account\.value\?\.claude|claude\?\.detected|oauthAccount/);
  assert.doesNotMatch(source, /console\.anthropic\.com\/settings\/keys|已登录 Claude Code/);
});

test("模型检测失败在 Provider 折叠态直接列出模型名称", () => {
  const source = readFileSync(modelsPagePath, "utf8");
  assert.match(
    source,
    /providerTestView\(provider\)\.failedRows\.slice\(0, 3\)/,
    "折叠态应直接列出失败模型,不能只显示通过/失败数量",
  );
});

test("模型检测视图一次构建统计并按失败优先排序", () => {
  const provider = makeTestProvider();
  let adapterTraversalCount = 0;
  const results = Object.fromEntries(provider.adapters.slice(0, 3).map((adapter, index) => [
    `result-${index}`,
    {
      adapterID: `result-${index}`,
      requestHash: adapter.requestHash,
      status: ["error", "running", "success"][index],
    },
  ]));

  const [view] = buildProviderModelTestViews([provider], {
    toAdapters: (item) => {
      adapterTraversalCount += 1;
      return item.adapters;
    },
    getRequestHash: (adapter) => adapter.requestHash,
    testResults: results,
  });
  assert.equal(adapterTraversalCount, 1, "每个 Provider 的模型列表只能遍历构建一次");
  assert.deepEqual(
    view.orderedRows.map((row) => row.adapter.modelID),
    ["error-model", "running-model", "success-model", "idle-model"],
  );
  assert.deepEqual(
    { total: view.total, failed: view.failed, running: view.running, passed: view.passed, idle: view.idle },
    { total: 4, failed: 1, running: 1, passed: 1, idle: 1 },
  );
  assert.deepEqual(view.failedRows.map((row) => row.adapter.modelID), ["error-model"]);
});

test("模型检测运行态在短 hash 碰撞时仍按 model ID 隔离", () => {
  const requestHash = "collision";
  const first = { modelID: "model-first", displayName: "Shared", requestHash };
  const second = { modelID: "model-second", displayName: "Shared", requestHash };
  const firstKey = buildModelAdapterTestViewKey(first, requestHash);
  const secondKey = buildModelAdapterTestViewKey(second, requestHash);
  assert.notEqual(firstKey, secondKey);
  const delimiterFirst = buildModelAdapterTestViewKey({ modelID: "a\nb", displayName: "c" }, requestHash);
  const delimiterSecond = buildModelAdapterTestViewKey({ modelID: "a", displayName: "b\nc" }, requestHash);
  assert.notEqual(delimiterFirst, delimiterSecond, "换行符不能造成视图 key 碰撞");

  const [view] = buildProviderModelTestViews(
    [{ id: "provider-collision", adapters: [first, second] }],
    {
      toAdapters: (provider) => provider.adapters,
      getRequestHash: (adapter) => adapter.requestHash,
      activeTests: { [firstKey]: true },
    },
  );
  assert.deepEqual(view.rows.map((row) => row.status), ["running", "idle"]);
});

test("模型检测披露控件关联各自控制的稳定结果区域", () => {
  const source = readFileSync(modelsPagePath, "utf8");
  assert.match(source, /:aria-controls="providerResultsID\(provider\)"/, "Provider 披露按钮应关联结果区域");
  assert.match(
    source,
    /:id="providerResultsID\(provider\)"\s+:hidden="expandedProviderKey !== providerKey\(provider\)"/,
    "Provider 结果区域应在折叠时保留稳定 id 并标记为隐藏",
  );
  assert.match(source, /encodeURIComponent\(providerKey\(provider\)\)/, "Provider 结果 id 不应使用会碰撞的字符替换");
  assert.match(source, /:aria-controls="errorDetailID\(row\)"/, "原始响应按钮应关联详情区域");
  assert.match(source, /encodeURIComponent\(row\.adapter\.modelID\)/, "原始响应 id 必须用 model ID 消除短 hash 碰撞");
  assert.match(
    source,
    /<div :id="errorDetailID\(row\)" :hidden="!isErrorExpanded\(row\)">/,
    "原始响应区域应在折叠时保留稳定 id 并标记为隐藏",
  );
});

test("模型重测动作使用独立翻译且所有 locale 已补齐", () => {
  const messageID = "6edb7f4d3b1a6bf2";
  const catalog = JSON.parse(readFileSync(i18nCatalogPath, "utf8"));
  assert.equal(catalog.entries[messageID]?.source, "重测模型");

  const expected = {
    "en-US": "Retest model",
    "ja-JP": "モデルを再テスト",
    "ru-RU": "Повторно проверить модель",
  };
  for (const [locale, path] of Object.entries(localePaths)) {
    const translations = JSON.parse(readFileSync(path, "utf8"));
    assert.equal(translations[messageID], expected[locale], `${locale} 必须使用模型重测语义`);
  }
});

test("模型检测原始响应默认收起并支持按模型展开", () => {
  const source = readFileSync(modelsPagePath, "utf8");
  assert.match(source, /v-if="isErrorExpanded\(row\)"/, "原始响应不应默认占满失败卡片");
  assert.match(source, /@click="toggleErrorDetail\(row\)"/, "每个失败模型应能独立展开原始响应");
  assert.match(source, /modelErrorSummary\(row\)/, "失败卡片应先显示可读摘要");
  assert.match(source, /error: "模型测试失败"/, "失败状态必须使用模型测试语义,不能复用账号检测文案");
  assert.match(source, />重测模型<\/Button>/, "重试动作必须使用模型测试专属文案");
});
