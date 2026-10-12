import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册，所以用动态 import。
const { buildProviderCloneDraft, uniqueProviderDisplayName, validateProviders } = await import("../src/state/appState.js");

// 复制渠道（C22）：复制只生成抽屉草稿，不落盘、不带 Key；保存时按新增追加，不碰源渠道。
const drawerPath = fileURLToPath(new URL("../src/components/providers/ProviderDrawer.vue", import.meta.url));
const modelsPagePath = fileURLToPath(new URL("../src/views/Models.vue", import.meta.url));
const srcDir = new URL("../src/", import.meta.url);

function makeProvider(overrides = {}) {
  return {
    id: "p-source",
    displayName: "Relay",
    type: "openai",
    baseURL: "https://relay.example.com/v1",
    apiKey: "sk-source",
    customHeadersEnabled: true,
    customHeadersJSON: '{"X-Team":"a"}',
    models: [
      { id: "m-1", modelID: "gpt-a", displayName: "GPT A", enabled: true, contextWindowTokens: 400000, reasoningEffort: "high" },
      { id: "m-2", modelID: "gpt-b", displayName: "GPT B", enabled: false },
    ],
    ...overrides,
  };
}

function functionBlock(source, signature) {
  const start = source.indexOf(signature);
  assert.ok(start >= 0, `未找到 ${signature}`);
  const end = source.indexOf("\n}\n", start);
  assert.ok(end > start, `${signature} 未正常闭合`);
  return source.slice(start, end);
}

function computedBlock(source, signature) {
  const start = source.indexOf(signature);
  assert.ok(start >= 0, `未找到 ${signature}`);
  const end = source.indexOf("\n});\n", start);
  assert.ok(end > start, `${signature} 未正常闭合`);
  return source.slice(start, end);
}

function listVueFiles(dirURL) {
  return readdirSync(dirURL, { withFileTypes: true }).flatMap((entry) => {
    const child = new URL(entry.name + (entry.isDirectory() ? "/" : ""), dirURL);
    if (entry.isDirectory()) return listVueFiles(child);
    return entry.name.endsWith(".vue") ? [fileURLToPath(child)] : [];
  });
}

test("复制草稿清空渠道 ID、每个模型的 ID 与 Key，其余配置原样带过来", () => {
  const source = makeProvider();
  const clone = buildProviderCloneDraft(source, [source]);
  assert.equal(clone.id, "");
  assert.equal(clone.apiKey, "", "Key 必须让用户重新填写");
  assert.deepEqual(clone.models.map((model) => model.id), ["", ""]);
  assert.equal(clone.baseURL, source.baseURL);
  assert.equal(clone.type, "openai");
  assert.equal(clone.customHeadersEnabled, true);
  assert.equal(clone.customHeadersJSON, source.customHeadersJSON);
  assert.deepEqual(clone.models.map((model) => model.enabled), [true, false], "启用状态照搬");
  assert.equal(clone.models[0].contextWindowTokens, 400000);
  assert.equal(clone.models[0].reasoningEffort, "high");
});

test("复制草稿的渠道名与模型名在完整原名后加「 (N)」，跳过所有渠道里已占用的名字", () => {
  const source = makeProvider();
  const other = makeProvider({ id: "p-other", displayName: "Relay (2)", models: [{ modelID: "x", displayName: "GPT A (2)" }] });
  const clone = buildProviderCloneDraft(source, [source, other]);
  assert.equal(clone.displayName, "Relay (3)");
  assert.deepEqual(clone.models.map((model) => model.displayName), ["GPT A (3)", "GPT B (2)"]);
  assert.deepEqual(clone.models.map((model) => model.modelID), ["gpt-a", "gpt-b"], "model ID 不变");
});

test("以数字结尾的名字复制后仍以完整原名开头，不会被改成另一个模型的名字", () => {
  const source = makeProvider({
    displayName: "OpenAI-2",
    models: [
      { id: "m-1", modelID: "gpt-5", enabled: true },
      { id: "m-2", modelID: "claude-sonnet-4-5", enabled: true },
      { id: "m-3", modelID: "kimi-k2-0905", displayName: "kimi-k2-0905", enabled: false },
    ],
  });
  const clone = buildProviderCloneDraft(source, [source]);
  assert.equal(clone.displayName, "OpenAI-2 (2)");
  assert.deepEqual(
    clone.models.map((model) => model.displayName),
    ["gpt-5 (2)", "claude-sonnet-4-5 (2)", "kimi-k2-0905 (2)"],
    "显示名就是 Cursor 模型列表里的名字，只能追加后缀，不能剥掉原名末尾的版本号",
  );
  assert.equal(validateProviders([source, { ...clone, apiKey: source.apiKey }]), "", "填回同一个 Key 也不撞 identity 键");
});

test("预设撞名仍走原来的 -N 规则，复制的命名不影响它", () => {
  assert.equal(uniqueProviderDisplayName("Relay", ["Relay"]), "Relay-1");
  assert.equal(uniqueProviderDisplayName("OpenAI-2", ["OpenAI-2"]), "OpenAI-1", "buildNextName 剥序号的旧行为不变");
});

test("即便填回同一个 Key，复制出的渠道也不会撞上源渠道的 identity 键", () => {
  const source = makeProvider();
  const clone = { ...buildProviderCloneDraft(source, [source]), apiKey: source.apiKey };
  assert.equal(validateProviders([source, clone]), "");
});

test("复制草稿是深拷贝，改草稿不会影响源渠道", () => {
  const source = makeProvider();
  const clone = buildProviderCloneDraft(source, [source]);
  clone.models[0].enabled = false;
  clone.models[0].contextWindowTokens = 1;
  assert.equal(source.models[0].enabled, true);
  assert.equal(source.models[0].contextWindowTokens, 400000);
  assert.equal(source.models[0].id, "m-1");
});

test("本机 Codex 账号只能有一个，不提供复制", () => {
  const local = makeProvider({ credentialSource: "local-codex", apiKey: "", baseURL: "https://chatgpt.com/backend-api/codex" });
  assert.equal(buildProviderCloneDraft(local, [local]), null);
});

test("渠道卡的复制入口对本机 Codex 账号隐藏，打开抽屉时不沿用编辑下标", () => {
  const page = readFileSync(modelsPagePath, "utf8");
  const buttonAt = page.indexOf('@click="openCloneDrawer(provider)"');
  assert.ok(buttonAt >= 0, "未找到复制入口");
  const button = page.slice(page.lastIndexOf("<Button", buttonAt), page.indexOf("</Button>", buttonAt));
  assert.match(button, /v-if="expandedProviderKey === providerKey\(provider\) && provider\.credentialSource !== 'local-codex'"/);
  assert.match(button, />复制$/);
  assert.match(functionBlock(page, "function openCloneDrawer("), /drawerIndex\.value = -1;\s*drawerCloneFrom\.value = appState\.providers\.indexOf\(provider\);/);
  assert.match(functionBlock(page, "function openDrawer("), /drawerCloneFrom\.value = -1;/, "编辑与新增入口必须退出复制模式");
  assert.match(page, /:clone-from="drawerCloneFrom"/);
});

test("复制不调用会立即落盘的 duplicateProviderAt", () => {
  for (const file of listVueFiles(srcDir)) {
    assert.doesNotMatch(readFileSync(file, "utf8"), /duplicateProviderAt/, `${file} 不应调用 duplicateProviderAt`);
  }
});

test("抽屉复制模式：初始草稿编辑优先，保存前跨渠道校验，并以 -1 追加", () => {
  const source = readFileSync(drawerPath, "utf8");
  assert.match(source, /\(\) => \[props\.visible, props\.index, props\.cloneFrom, props\.discoverOnOpen\]/);
  const initial = functionBlock(source, "function initialDraft(");
  const editAt = initial.indexOf("if (source) return normalizeProvider(source);");
  const cloneAt = initial.indexOf("buildProviderCloneDraft(cloneSource, appState.providers)");
  assert.ok(editAt >= 0 && cloneAt > editAt, "编辑已有渠道的路径必须排在复制之前，行为与原来一致");
  assert.match(initial, /return clone \|\| \{ \.\.\.createEmptyProvider\(\), type: props\.defaultType \};/);
  const save = functionBlock(source, "async function handleSave(");
  const placeholderAt = save.indexOf("findURLPlaceholder(draft.baseURL)");
  const conflictAt = save.indexOf("isClone.value ? validateProviders([...appState.providers, draft]) : \"\"");
  const saveAt = save.indexOf("saveProviderAt(isClone.value ? -1 : props.index, draft)");
  assert.ok(placeholderAt >= 0 && conflictAt > placeholderAt && saveAt > conflictAt, "跨渠道校验在原有校验之后、写盘之前");
  assert.match(save, /if \(conflict\) \{\s*saveError\.value = `[^`]*\$\{conflict\}`;\s*return;\s*\}/);
});

test("非复制模式的标题与眉题不变", () => {
  const source = readFileSync(drawerPath, "utf8");
  assert.match(computedBlock(source, "const title = computed("), /return isNew\.value \? "新增渠道" : draft\.displayName \|\| "管理渠道";/);
  assert.match(computedBlock(source, "const drawerKicker = computed("), /return isNew\.value \? "新增 PROVIDER" : "编辑 PROVIDER";/);
  assert.match(source, /<span v-if="isClone"[^>]*>\s*复制不会带上原渠道的 API Key/);
});
