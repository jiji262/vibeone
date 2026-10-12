import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount, textOf, buttonsByText, clickButton } from "./vueMount.mjs";
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { h, reactive, nextTick } from "vue";

// Only replace the browser-only layout; all editing, model rows and persistence stay real.
registerHooks({
  load(url, context, nextLoad) {
    if (!url.endsWith("/components/ui/Drawer.vue")) return nextLoad(url, context);
    return {
      format: "module", shortCircuit: true,
      source: `import { h } from 'vue'; export default {
        props: ['visible', 'title', 'kicker'], emits: ['close'],
        setup(props, { slots }) { return () => props.visible
          ? h('section', {}, ['status', 'default', 'footer'].flatMap(name => slots[name]?.() || [])) : null; }
      };`,
    };
  },
});
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { appState, normalizeProvider } = await import("../src/state/appState.js");
const { default: LocalAccountCard } = await import("../src/components/providers/LocalAccountCard.vue");
const { default: ProviderDrawer } = await import("../src/components/providers/ProviderDrawer.vue");
const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/proxyservice.js", import.meta.url), "utf8");
const methods = new Map([...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)]
  .map(([, name, id]) => [Number(id), name]));
const settle = async () => { await new Promise(resolve => setTimeout(resolve, 0)); await nextTick(); };
const snapshot = value => JSON.parse(JSON.stringify(value));
function gate() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}
function provider(overrides = {}) {
  return normalizeProvider({
    id: "provider-local", displayName: "Local fixture", type: "openai", credentialSource: "local-codex",
    baseURL: "https://chatgpt.com/backend-api/codex", apiKey: "",
    models: [
      { id: "model-kept", modelID: "kept", displayName: "My custom name", enabled: true,
        reasoningEffort: "high", contextWindowTokens: 64000, maxCompletionTokens: 4096,
        promptCacheMode: "off", openAIEndpoint: "/v1/responses" },
      { id: "model-disabled", modelID: "disabled", displayName: "Stay disabled", enabled: false },
      { id: "model-missing", modelID: "missing", displayName: "Keep missing", enabled: true },
    ], ...overrides,
  });
}
const result = (...ids) => ({ endpoint: "fixture://models", models: ids.map(id => ({ id, displayName: `Remote ${id}` })) });
function bridge(providers = [provider()], responses = {}) {
  let persisted = { providers: snapshot(providers), routing: { mode: "local" } };
  appState.providers = snapshot(providers);
  appState.configSaving = false;
  const calls = [];
  setTransport({
    call: async (objectID, _method, _window, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methods.get(args?.methodID);
      assert.ok(name, `Unknown binding ${args?.methodID}`);
      const values = args?.args || [];
      calls.push({ name, args: snapshot(values) });
      if (name in responses) {
        const response = responses[name];
        return snapshot(typeof response === "function" ? await response(...values) : response);
      }
      if (name === "GetLocalAccountStatus") return { codex: { status: "ok", planType: "fixture" } };
      if (name === "ResolveModelCapabilities") return [];
      if (name === "LoadUserConfig") return snapshot(persisted);
      if (name === "SaveUserConfig") { persisted = snapshot(values[0]); return null; }
      throw new Error(`Unexpected bridge call: ${name}`);
    },
  });
  return { calls, discoveries: () => calls.filter(call => call.name === "DiscoverProviderModels"),
    saves: () => calls.filter(call => call.name === "SaveUserConfig") };
}
function drawer(t, props = {}) {
  const state = reactive({ visible: true, index: 0, discoverOnOpen: true, ...props });
  const mounted = mount({ setup: () => () => state.mounted === false ? null : h(ProviderDrawer, state) });
  t.after(mounted.unmount);
  return { ...mounted, state };
}
function nodes(root, predicate) {
  return [root, ...root.children.flatMap(child => nodes(child, predicate))].filter(predicate);
}
function saveButton(root) {
  return nodes(root, node => node.tag === "button" && /^保存 \d+ 个模型$/.test(textOf(node).trim()))[0];
}
function modelNames(root) {
  return nodes(root, node => node.tag === "span" && ["kept", "disabled", "missing", "new", "old", "fresh"].includes(node.props.title))
    .map(node => node.props.title);
}
function modelSwitch(root, id) {
  const marker = nodes(root, node => node.tag === "span" && node.props.title === id)[0];
  assert.ok(marker, `Missing model ${id}`);
  return marker.parent.children.find(node => node.tag === "button");
}

for (const status of ["ok", "invalidated"]) {
  test(`real card discovery click emits provider index with ${status} login`, async t => {
    const fake = bridge([provider({ id: "ordinary", credentialSource: "", apiKey: "fixture-key" }), provider()],
      { GetLocalAccountStatus: { codex: { status } } });
    const emitted = [];
    const { root, unmount } = mount(LocalAccountCard, { onDiscover: index => emitted.push(index) });
    t.after(unmount);
    await settle();
    clickButton(root, "获取模型列表");
    assert.deepEqual(emitted, [1]);
    assert.equal(fake.discoveries().length, 0);
    assert.equal(fake.saves().length, 0);
  });
}
test("card without local provider has no discovery button", async t => {
  bridge([]);
  const { root, unmount } = mount(LocalAccountCard);
  t.after(unmount);
  await settle();
  assert.equal(buttonsByText(root, "获取模型列表").length, 0);
});
test("Models routes card discovery to the auto-discover drawer (asset-free wiring check)", () => {
  const source = readFileSync(new URL("../src/views/Models.vue", import.meta.url), "utf8");
  assert.match(source, /@discover="\(index\) => openDrawer\(index, true\)"/);
  assert.match(source, /function openDrawer\(index, discoverOnOpen = false\)\s*\{[^}]*drawerDiscoverOnOpen\.value = discoverOnOpen;/);
  assert.match(source, /:discover-on-open="drawerDiscoverOnOpen"/);
});
test("auto-discovery runs once per opening; pending refresh and save are disabled", async t => {
  const pending = gate();
  const fake = bridge(undefined, { DiscoverProviderModels: () => pending.promise });
  const { root, state } = drawer(t, { visible: false });
  await settle();
  assert.equal(fake.discoveries().length, 0);
  state.visible = true;
  await settle();
  assert.equal(fake.discoveries().length, 1);
  assert.equal(fake.discoveries()[0].args[0].credentialSource, "local-codex");
  const loading = buttonsByText(root, "拉取中...")[0];
  assert.equal(loading.props.disabled, true);
  assert.equal(saveButton(root).props.disabled, true);
  loading.props.onClick(); // Exercise the handler guard, not just the disabled DOM property.
  await settle();
  assert.equal(fake.discoveries().length, 1);
  pending.resolve(result("kept", "new"));
  await settle();
  assert.equal(fake.discoveries().length, 1);
  assert.equal(saveButton(root).props.disabled, false);
  assert.equal(fake.saves().length, 0);
});
test("normal editing does not auto-fetch and local modelsURL is hidden only for local providers", async t => {
  const fake = bridge();
  const { root, state } = drawer(t, { discoverOnOpen: false });
  await settle();
  assert.equal(fake.discoveries().length, 0);
  assert.equal(nodes(root, node => node.tag === "input" && node.props.placeholder === "留空自动使用 /v1/models").length, 0);
  appState.providers.push(provider({ id: "ordinary", credentialSource: "", apiKey: "fixture-key", baseURL: "https://fixture.invalid/v1" }));
  state.index = 1;
  await settle();
  assert.equal(nodes(root, node => node.tag === "input" && node.props.placeholder === "留空自动使用 /v1/models").length, 1);
  assert.equal(fake.discoveries().length, 0);
});
for (const late of ["success", "error"]) {
  test(`close/reopen ignores late ${late} without clearing new loading or errors`, async t => {
    const old = gate(), fresh = gate();
    let count = 0;
    const fake = bridge(undefined, { DiscoverProviderModels: () => (++count === 1 ? old.promise : fresh.promise) });
    const { root, state } = drawer(t);
    await settle();
    state.visible = false;
    await settle();
    state.visible = true;
    await settle();
    assert.equal(fake.discoveries().length, 2);
    if (late === "success") old.resolve(result("old"));
    else old.reject(new Error("old failure"));
    await settle();
    assert.equal(saveButton(root).props.disabled, true);
    assert.equal(buttonsByText(root, "拉取中...").length, 1);
    assert.doesNotMatch(textOf(root), /old failure/);
    assert.deepEqual(modelNames(root), ["kept", "disabled", "missing"]);
    fresh.resolve(result("fresh"));
    await settle();
    assert.deepEqual(modelNames(root), ["fresh", "kept", "disabled", "missing"]);
    assert.equal(saveButton(root).props.disabled, false);
  });
  test(`late ${late} cannot erase a newer discovery error`, async t => {
    const old = gate(), fresh = gate();
    let count = 0;
    bridge(undefined, { DiscoverProviderModels: () => (++count === 1 ? old.promise : fresh.promise) });
    const { root, state } = drawer(t);
    await settle();
    state.visible = false;
    await settle();
    state.visible = true;
    await settle();
    fresh.reject(new Error("current failure"));
    await settle();
    if (late === "success") old.resolve(result("old"));
    else old.reject(new Error("old failure"));
    await settle();
    assert.match(textOf(root), /current failure/);
    assert.doesNotMatch(textOf(root), /old failure/);
    assert.deepEqual(modelNames(root), ["kept", "disabled", "missing"]);
    assert.equal(saveButton(root).props.disabled, false);
  });
}
for (const change of ["index", "clone", "connection", "unmount"]) {
  test(`${change} invalidates an in-flight discovery`, async t => {
    const old = gate(), fresh = gate();
    let count = 0;
    const fake = bridge([provider(), provider({ id: "ordinary", credentialSource: "", apiKey: "fixture-key" })],
      { DiscoverProviderModels: () => (++count === 1 ? old.promise : fresh.promise) });
    const { root, state } = drawer(t);
    await settle();
    if (change === "index") state.index = 1;
    if (change === "clone") { state.index = -1; state.cloneFrom = 1; }
    if (change === "connection") {
      nodes(root, node => node.tag === "button" && node.props["aria-label"] === "自定义请求头")[0].props.onClick();
    }
    if (change === "unmount") state.mounted = false;
    await settle();
    if (change === "connection") {
      assert.equal(saveButton(root).props.disabled, false);
      clickButton(root, "刷新列表");
      await settle();
    }
    old.resolve(result("old"));
    await settle();
    assert.equal(modelNames(root).includes("old"), false);
    if (change === "unmount") {
      assert.equal(textOf(root), "");
      assert.equal(fake.discoveries().length, 1);
    } else {
      assert.equal(fake.discoveries().length, 2);
      assert.equal(saveButton(root).props.disabled, true);
      fresh.resolve(result("fresh"));
      await settle();
      assert.equal(modelNames(root).includes("fresh"), true);
      assert.equal(saveButton(root).props.disabled, false);
    }
    assert.equal(fake.saves().length, 0);
  });
}
for (const response of ["failure", "empty"]) {
  test(`${response} discovery preserves existing models and never persists`, async t => {
    const fake = bridge(undefined, { DiscoverProviderModels: () => {
      if (response === "failure") throw new Error("fixture discovery failed");
      return result();
    } });
    const before = snapshot(appState.providers);
    const { root } = drawer(t);
    await settle();
    assert.deepEqual(modelNames(root), ["kept", "disabled", "missing"]);
    assert.match(textOf(root), response === "failure" ? /fixture discovery failed/ : /没有发现可用模型/);
    assert.deepEqual(snapshot(appState.providers), before);
    assert.equal(fake.saves().length, 0);
    clickButton(root, "保存 2 个模型");
    await settle();
    assert.equal(fake.saves().length, 1);
    assert.deepEqual(fake.saves()[0].args[0].providers[0].models, before[0].models);
  });
}
test("repeated discovery merges real rows without auto-enabling or saving; explicit enable/save preserves custom models", async t => {
  const fake = bridge(undefined, { DiscoverProviderModels: result("kept", "disabled", "new") });
  const before = snapshot(appState.providers);
  const { root } = drawer(t);
  await settle();
  clickButton(root, "刷新列表");
  await settle();
  assert.equal(fake.discoveries().length, 2);
  assert.deepEqual(modelNames(root), ["kept", "disabled", "new", "missing"]);
  assert.deepEqual(snapshot(appState.providers), before);
  assert.equal(fake.saves().length, 0);
  assert.equal(modelSwitch(root, "new").props["aria-pressed"], false);
  assert.equal(modelSwitch(root, "disabled").props["aria-pressed"], false);
  modelSwitch(root, "new").props.onClick();
  await settle();
  clickButton(root, "保存 3 个模型");
  await settle();
  assert.equal(fake.saves().length, 1);
  const saved = fake.saves()[0].args[0].providers[0];
  assert.equal(saved.id, before[0].id);
  assert.deepEqual(saved.models.filter(model => model.modelID !== "new"), before[0].models);
  assert.equal(saved.models.length, 4);
  assert.equal(saved.models.find(model => model.modelID === "new").enabled, true);
});

test("model-list action has translations in every supported locale", () => {
  const id = "370174b64fed3436";
  const catalog = JSON.parse(readFileSync(new URL("../src/i18n/generated/catalog.json", import.meta.url), "utf8"));
  assert.equal(catalog.entries[id]?.source, "获取模型列表");
  const expected = {
    "en-US": "Fetch model list",
    "ja-JP": "モデル一覧を取得",
    "ru-RU": "Получить список моделей",
  };
  for (const [locale, translation] of Object.entries(expected)) {
    const messages = JSON.parse(readFileSync(new URL(`../src/i18n/locales/${locale}.json`, import.meta.url), "utf8"));
    assert.equal(messages[id], translation);
  }
});
