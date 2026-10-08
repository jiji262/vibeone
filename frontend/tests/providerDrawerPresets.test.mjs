import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册，所以用动态 import。
const { uniqueProviderDisplayName } = await import("../src/state/appState.js");

// 渠道模板增强（C19）：仓库没有 Vue 组件挂载设施，抽屉行为用纯函数单测 + 源码定向静态断言钉住。
const drawerPath = fileURLToPath(new URL("../src/components/providers/ProviderDrawer.vue", import.meta.url));
const pickerPath = fileURLToPath(new URL("../src/components/providers/ProviderPresetPicker.vue", import.meta.url));

function functionBlock(source, signature) {
  const start = source.indexOf(signature);
  assert.ok(start >= 0, `未找到 ${signature}`);
  const end = source.indexOf("\n}\n", start);
  assert.ok(end > start, `${signature} 未正常闭合`);
  return source.slice(start, end);
}

function tagBlock(source, marker) {
  const markerIndex = source.indexOf(marker);
  assert.ok(markerIndex >= 0, `未找到 ${marker}`);
  const start = source.lastIndexOf("<", markerIndex);
  const end = source.indexOf("/>", markerIndex);
  return source.slice(start, end);
}

test("预设名不与已有渠道重名：没撞名时原样保留", () => {
  assert.equal(uniqueProviderDisplayName("DeepSeek", []), "DeepSeek");
  assert.equal(uniqueProviderDisplayName("DeepSeek", ["OpenAI", "", undefined]), "DeepSeek");
});

test("预设名与已有渠道撞名时加 -N 后缀并跳过已占用的序号", () => {
  assert.equal(uniqueProviderDisplayName("DeepSeek", ["DeepSeek"]), "DeepSeek-1");
  assert.equal(uniqueProviderDisplayName("DeepSeek", ["DeepSeek", "DeepSeek-1"]), "DeepSeek-2");
  assert.equal(uniqueProviderDisplayName("DeepSeek (Anthropic)", new Set(["DeepSeek (Anthropic)"])), "DeepSeek (Anthropic)-1");
});

test("applyPreset 只在名称为空时填名，并经去重 helper", () => {
  const block = functionBlock(readFileSync(drawerPath, "utf8"), "function applyPreset(");
  assert.match(block, /if \(!draft\.displayName\) \{?\s*draft\.displayName = uniqueProviderDisplayName\(/);
  assert.match(block, /appState\.providers\.map\(\(provider\) => provider\.displayName\)/);
});

test("保存前拦下地址里的 {} 占位符，且排在原有校验之后", () => {
  const block = functionBlock(readFileSync(drawerPath, "utf8"), "async function handleSave(");
  const validateAt = block.indexOf("validateProviders([draft])");
  const placeholderAt = block.indexOf("findURLPlaceholder(draft.baseURL)");
  const saveAt = block.indexOf("saveProviderAt(");
  assert.ok(validateAt >= 0 && placeholderAt > validateAt, "原有校验文案优先，占位符检查在其后");
  assert.ok(saveAt > placeholderAt, "占位符检查必须在写盘之前");
  // 只查调用出现过不够：条件被短路、漏了 return 都会让占位符照样写盘。
  assert.match(
    block,
    /const placeholder = findURLPlaceholder\(draft\.baseURL\);\s*if \(placeholder\) \{\s*saveError\.value = `[^`]*\$\{placeholder\}[^`]*`;\s*return;\s*\}/,
    "命中占位符时必须写错误并 return",
  );
  assert.doesNotMatch(readFileSync(drawerPath, "utf8"), /validateProviders[\s\S]{0,40}findURLPlaceholder/,
    "占位符拦截只放在抽屉，不进共享的 validateProviders");
});

test("Key 输入框占位绑定预设字段，预设回显按类型反查", () => {
  const source = readFileSync(drawerPath, "utf8");
  assert.match(tagBlock(source, 'v-model="draft.apiKey"'), /:placeholder="apiKeyPlaceholder"/);
  assert.match(source, /const apiKeyPlaceholder = computed\(\(\) => presetKeyPlaceholder\(selectedPreset\.value, draft\.type\)\)/);
  assert.match(functionBlock(source, "function resetDraft("), /findPresetByBaseURL\(draft\.baseURL, draft\.type\)/);
});

test("预设选择器只在新增渠道时出现，原有文案与锚点不变", () => {
  const drawer = readFileSync(drawerPath, "utf8");
  assert.match(drawer, /<ProviderPresetPicker\s+v-if="isNew"/);
  const picker = readFileSync(pickerPath, "utf8");
  assert.match(picker, /该预设地址含 \{\} 占位符，请替换为厂商分配的值再保存。/);
  assert.match(picker, /placeholder="选择常用厂商 \/ 中转站…"/);
  assert.match(picker, /aria-label="渠道预设"/);
  assert.match(picker, /从预设开始 <span class="font-normal text-ink-3">可选<\/span>/);
});

test("「去获取 API Key」只在预设带 keyURL 时出现，走系统浏览器打开", () => {
  const picker = readFileSync(pickerPath, "utf8");
  assert.match(picker, /v-if="selectedPreset\?\.keyURL"/);
  assert.match(picker, /Browser\.OpenURL\(selectedPreset\.value\.keyURL\)/);
  assert.match(picker, /去获取 API Key/);
});

test("选中不提供模型列表的预设时提示手工添加，其他预设不提示", () => {
  const picker = readFileSync(pickerPath, "utf8");
  assert.match(picker, /const modelListHint = computed\(\(\) =>\s*selectedPreset\.value\?\.noModelList \? "[^"]*手工添加[^"]*" : ""\)/);
  assert.match(picker, /<span v-if="modelListHint"[^>]*>\{\{ modelListHint \}\}<\/span>/);
});
