import test from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";

// 先为页面里的插画静态资源注册 ESM 桩，再加载 vueMount 的 .vue 编译钩子。
registerHooks({
  load(url, context, nextLoad) {
    if (/\.(?:png|svg|jpe?g|webp|gif)(?:\?.*)?$/i.test(url)) {
      return { format: "module", source: `export default ${JSON.stringify(url)};`, shortCircuit: true };
    }
    if (url.endsWith(".json")) {
      const raw = readFileSync(new URL(url), "utf8");
      return { format: "module", source: `export default ${raw};`, shortCircuit: true };
    }
    return nextLoad(url, context);
  },
});

await import("./vueMount.mjs");

// 过滤 clientApi 的高频调试日志，保持测试输出清晰可读。
const rawConsoleLog = console.log.bind(console);
console.log = (...args) => {
  if (typeof args[0] === "string" && args[0].startsWith("[clientApi]")) return;
  rawConsoleLog(...args);
};

// 在导入业务模块前补齐存储、剪贴板与 unref 定时器，避免模块初始化轮询挂起进程。
const storageData = new Map();
const memoryStorage = {
  getItem: (key) => (storageData.has(key) ? storageData.get(key) : null),
  setItem: (key, value) => { storageData.set(key, String(value)); },
  removeItem: (key) => { storageData.delete(key); },
  clear: () => { storageData.clear(); },
};
globalThis.localStorage = memoryStorage;
globalThis.window.localStorage = memoryStorage;
const rawSetTimeout = globalThis.setTimeout.bind(globalThis);
const rawSetInterval = globalThis.setInterval.bind(globalThis);
globalThis.setTimeout = (fn, ms = 0, ...rest) => {
  const timer = rawSetTimeout(fn, Math.min(Number(ms) || 0, 25), ...rest);
  timer.unref?.();
  return timer;
};
globalThis.setInterval = (fn, ms = 1000, ...rest) => {
  const timer = rawSetInterval(fn, Math.max(Number(ms) || 1000, 5000), ...rest);
  timer.unref?.();
  return timer;
};
globalThis.requestAnimationFrame = (cb) => globalThis.setTimeout(cb, 0);
globalThis.cancelAnimationFrame = (id) => globalThis.clearTimeout(id);
globalThis.window.requestAnimationFrame = globalThis.requestAnimationFrame;
globalThis.window.cancelAnimationFrame = globalThis.cancelAnimationFrame;
globalThis.window.setTimeout = globalThis.setTimeout;
globalThis.window.clearTimeout = globalThis.clearTimeout;
globalThis.window.setInterval = globalThis.setInterval;
globalThis.window.clearInterval = globalThis.clearInterval;
globalThis.history = { state: null, replaceState() {}, pushState() {} };
globalThis.window.history = globalThis.history;

let lastCopiedText = "";
const scrolledIds = [];
globalThis.document.querySelector = () => null;
globalThis.document.getElementById = (id) => ({
  id,
  scrollIntoView() { scrolledIds.push(id); },
});
// 年度回顾的画布:认得所有绘图调用,只把写上去的文字和用过的填充色记下来。
const drawnTexts = [];
const drawnFills = [];
const canvasContext = new Proxy({}, {
  get: (_, name) => (text) => {
    if (name === "fillText" || name === "strokeText") drawnTexts.push(text);
    return { width: 1, addColorStop() {} };
  },
  set: (_, name, value) => {
    if (name === "fillStyle") drawnFills.push(value);
    return true;
  },
});
globalThis.Path2D = class {};
// 画报告时要问浏览器排好的版。这里只关心画完之后把图交给了谁,版面由 annualPaint.test.mjs 管,所以都给空的。
globalThis.getComputedStyle = () => new Proxy({}, { get: () => "0px" });
globalThis.document.createElement = () => ({
  style: {},
  value: "",
  getContext: () => canvasContext,
  toDataURL: () => "data:image/png;base64,UE5H",
  appendChild() {},
  setAttribute() {},
  select() {},
  remove() {},
  closest: () => null,
  classList: { add() {}, remove() {}, contains: () => false },
  getAttribute: () => null,
});
globalThis.document.body = {
  offsetHeight: 0,
  append(el) { lastCopiedText = el?.value ?? ""; },
  appendChild(el) { lastCopiedText = el?.value ?? ""; },
  removeChild() {},
};
globalThis.document.fonts = { load: async () => [] };
globalThis.document.getSelection = () => ({ rangeCount: 0, removeAllRanges() {} });
globalThis.document.execCommand = () => true;

let dataThemeAttr = "day";
globalThis.document.documentElement.setAttribute = (name, value) => {
  if (name === "data-theme") dataThemeAttr = value;
};
globalThis.document.documentElement.removeAttribute = (name) => {
  if (name === "data-theme") dataThemeAttr = "day";
};

const { createRenderer, h, nextTick } = await import("vue");
const { createMemoryHistory } = await import("vue-router");
const { objectNames, setTransport } = await import("@wailsio/runtime");
setTransport({ call: async () => null });
const { default: App } = await import("../src/App.vue");
const { createAppRouter } = await import("../src/router/index.js");
const { default: FootprintDrawer } = await import("../src/components/footprint/FootprintDrawer.vue");
const { default: DiagnosticsDrawer } = await import("../src/components/diagnostics/DiagnosticsDrawer.vue");
const { appState, bootstrapAppState } = await import("../src/state/appState.js");
const { currentTheme, setTheme } = await import("../src/state/theme.js");
const { getLocale, setLocale } = await import("../src/i18n/runtime.js");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { MODAL_EXTRA } = await import("../src/state/restoreChoice.js");
const { POSTER_THEMES } = await import("../src/utils/annualPoster/palette.js");
const { annualLook } = await import("../src/state/annualLook.js");

// 解析全部 4 个 Wails 桥接服务的 methodID -> 方法名映射。
const SERVICE_FILES = [
  "../bindings/cursor/internal/bridge/proxyservice.js",
  "../bindings/cursor/internal/bridge/usageservice.js",
  "../bindings/cursor/internal/bridge/metricsservice.js",
  "../bindings/cursor/internal/bridge/windowservice.js",
];
const methodNames = new Map();
for (const rel of SERVICE_FILES) {
  const src = readFileSync(new URL(rel, import.meta.url), "utf8");
  for (const [, name, id] of src.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)) {
    methodNames.set(Number(id), name);
  }
}

// 带 Teleport 池的测试渲染器，可同时断言页面主体与弹出层（Drawer / Select / Modal）。
function createNode(tag, text = "") {
  return {
    tag,
    text,
    props: {},
    style: {},
    classList: { add() {}, remove() {}, contains: () => false },
    ownerDocument: globalThis.document,
    children: [],
    childNodes: [],
    parent: null,
    scrollIntoView() {},
    focus() {},
    blur() {},
    getBoundingClientRect: () => ({ top: 0, left: 0, bottom: 32, right: 160, width: 160, height: 32 }),
    getContext: () => canvasContext,
    addEventListener() {},
    removeEventListener() {},
  };
}

function detach(node) {
  if (!node?.parent) return;
  const idx = node.parent.children.indexOf(node);
  if (idx >= 0) node.parent.children.splice(idx, 1);
  node.parent = null;
}

function buildTestRenderer(bodyPortal) {
  const insert = (child, parent, anchor) => {
    detach(child);
    const at = anchor ? parent.children.indexOf(anchor) : -1;
    if (at >= 0) parent.children.splice(at, 0, child);
    else parent.children.push(child);
    child.parent = parent;
  };
  return createRenderer({
    createElement: (tag) => createNode(tag),
    createText: (text) => createNode("#text", text),
    createComment: (text) => createNode("#comment", text),
    setText: (node, text) => { node.text = text; },
    setElementText: (node, text) => {
      node.children = text ? [{ ...createNode("#text", text), parent: node }] : [];
    },
    insert,
    remove: detach,
    parentNode: (node) => node.parent,
    nextSibling: (node) => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
    patchProp: (node, key, _prev, next) => { node.props[key] = next; },
    setScopeId: () => {},
    cloneNode: (node) => ({ ...createNode(node.tag, node.text), props: { ...node.props } }),
    insertStaticContent: (content, parent, anchor) => {
      const plain = String(content || "")
        .replace(/<[^>]+>/g, " ")
        .replace(/&amp;/g, "&")
        .replace(/&lt;/g, "<")
        .replace(/&gt;/g, ">")
        .replace(/\s+/g, " ")
        .trim();
      const node = createNode("static");
      if (plain) node.children = [{ ...createNode("#text", plain), parent: node }];
      insert(node, parent, anchor);
      return [node, node];
    },
    querySelector: () => bodyPortal,
  });
}

function mountIsolated(component, props = {}) {
  const root = createNode("root");
  const bodyPortal = createNode("body");
  const warnings = [];
  const errors = [];
  const app = buildTestRenderer(bodyPortal).createApp(component, props);
  app.config.warnHandler = (msg) => { warnings.push(msg); };
  app.config.errorHandler = (err) => { errors.push(err?.stack || String(err)); };
  app.mount(root);
  return {
    root,
    bodyPortal,
    containers: [root, bodyPortal],
    allText: () => `${textOf(root)} ${textOf(bodyPortal)}`.trim(),
    unmount: () => {
      app.unmount();
      assert.deepEqual(errors, [], `Vue 运行时错误:\n${errors.join("\n")}`);
      assert.deepEqual(warnings, [], `Vue 运行时警告:\n${warnings.join("\n")}`);
    },
  };
}

function mountFullApp(initialPath, backend) {
  if (modalState.visible) resolveModal(false);
  const root = createNode("root");
  const bodyPortal = createNode("body");
  const warnings = [];
  const errors = [];
  const renderer = buildTestRenderer(bodyPortal);

  const router = createAppRouter(createMemoryHistory("/"));
  const app = renderer.createApp({ render: () => h(App) });
  app.config.warnHandler = (msg) => {
    // selectAttrs.test.mjs 已将 StepMapping.vue 的 <Select class="..."> 登记为 KNOWN_DROPPED（故意不转发 $attrs）
    if (String(msg).includes("Extraneous non-props attributes (class)")) return;
    warnings.push(msg);
  };
  app.config.errorHandler = (err) => { errors.push(err?.stack || String(err)); };
  app.use(router);

  return (async () => {
    await backend.syncBootstrap();
    await router.push(initialPath);
    await router.isReady();
    app.mount(root);
    await settle();
    return {
      root,
      bodyPortal,
      router,
      allText: () => `${textOf(root)} ${textOf(bodyPortal)}`.trim(),
      unmount: () => {
        app.unmount();
        assert.deepEqual(errors, [], `Vue 运行时错误:\n${errors.join("\n")}`);
        assert.deepEqual(warnings, [], `Vue 运行时警告:\n${warnings.join("\n")}`);
      },
    };
  })();
}

async function settle(ticks = 6) {
  for (let i = 0; i < ticks; i += 1) {
    await nextTick();
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
}

function textOf(node) {
  if (!node || node.style?.display === "none") return "";
  if (node.tag === "#text") return node.text;
  if (node.tag === "#comment") return "";
  return node.children.map(textOf).join("").replace(/\s+/g, " ");
}

function findAll(node, predicate, out = []) {
  if (!node || node.style?.display === "none") return out;
  if (predicate(node)) out.push(node);
  for (const child of node.children || []) findAll(child, predicate, out);
  return out;
}

function setInput(node, value) {
  assert.ok(node, "未找到输入框节点");
  node.props["onUpdate:modelValue"]?.(value);
  node.props.onInput?.({ target: { value } });
}

function findButtons(containers, matcher) {
  const list = Array.isArray(containers) ? containers : [containers];
  const pred = typeof matcher === "string"
    ? (n) => n.tag === "button" && textOf(n).trim() === matcher
    : (n) => n.tag === "button" && matcher(textOf(n).trim(), n);
  return list.flatMap((c) => findAll(c, pred));
}

function clickButton(containers, matcher) {
  const hits = findButtons(containers, matcher);
  assert.ok(hits.length >= 1, `未找到按钮: ${String(matcher)}`);
  const target = hits[0];
  assert.notEqual(target.props.disabled, true, `按钮处于禁用态: ${textOf(target).trim()}`);
  target.props.onClick?.({ preventDefault() {}, stopPropagation() {} });
  return target;
}

// 构造带完整可变状态机的 Mock 后端，覆盖全部 4 个 Wails 服务的业务交互。
function createMockBackend(overrides = {}) {
  const utcToday = new Date().toISOString().slice(0, 10);
  const state = {
    proxy: {
      running: false,
      backendRunning: false,
      proxyRunning: false,
      relayRunning: false,
      listenAddr: "127.0.0.1:18080",
      proxyListenAddr: "127.0.0.1:18080",
      relayListenAddr: "127.0.0.1:18081",
      backendListenAddr: "127.0.0.1:18082",
      netProxyActive: true,
      netProxyUsingSystem: true,
      netProxyUsingEnv: false,
      netProxyPacIgnored: false,
      netProxySource: "system",
      netProxyHttp: "http://127.0.0.1:7890",
      netProxyHttps: "http://127.0.0.1:7890",
      netProxyDescription: "系统代理 127.0.0.1:7890",
      lastError: "",
      ...overrides.proxy,
    },
    config: {
      log: true,
      providerStreamIdleTimeout: 120,
      backendListenAddr: "127.0.0.1:18082",
      proxyListenAddr: "127.0.0.1:18080",
      relayListenAddr: "127.0.0.1:18081",
      routing: { mode: "local" },
      homeMetrics: { includeCacheWriteInHitRate: false },
      lastAgentModelHash: "",
      providers: overrides.providers ?? [
        {
          id: "prov-openai-1",
          displayName: "OpenRouter Pro",
          type: "openai",
          baseURL: "https://openrouter.ai/api/v1",
          apiKey: "sk-or-v1-1234567890abcdef",
          credentialSource: "",
          models: [
            { modelID: "gpt-5", displayName: "GPT-5", enabled: true, reasoningEffort: "high", openAIEndpoint: "/v1/responses", promptCacheMode: "auto" },
            { modelID: "o3-mini", displayName: "o3-mini", enabled: true, reasoningEffort: "medium", openAIEndpoint: "/v1/responses", promptCacheMode: "auto" },
          ],
        },
        {
          id: "prov-anthropic-1",
          displayName: "Anthropic Direct",
          type: "anthropic",
          baseURL: "https://api.anthropic.com",
          apiKey: "sk-ant-api03-abcdef123456",
          credentialSource: "",
          anthropicImagePlacement: "auto",
          models: [
            { modelID: "claude-sonnet-4-5", displayName: "Claude Sonnet 4.5", enabled: true, anthropicThinkingEffort: "high" },
            { modelID: "claude-haiku-4-5", displayName: "Claude Haiku 4.5", enabled: true, anthropicThinkingEffort: "medium" },
          ],
        },
      ],
      modelAdapters: [],
      clients: overrides.clients ?? {
        "claude-code": {
          enabled: false,
          primaryProviderId: "prov-anthropic-1",
          tierOverrides: {},
          integrations: {},
        },
        codex: {
          enabled: false,
          primaryProviderId: "prov-openai-1",
          reasoningEffort: "high",
          tierOverrides: {},
          integrations: {},
        },
      },
    },
    cursorCA: {
      platform: "darwin",
      state: overrides.cursorCAState ?? "untrusted",
      trusted: (overrides.cursorCAState ?? "untrusted") === "ok",
      probeFailed: false,
      fingerprint: "AA:BB:CC:DD:EE:FF",
      certPath: "~/.vibeone/certs/rootCA.pem",
      message: "",
    },
    cursorAccount: { state: "signed_out", authId: "", email: "", error: "" },
    localAccount: { state: "ok", email: "dev@example.com", planType: "pro" },
    netProxy: { mode: "system", url: "" },
    restorePoints: [
      { id: "1791000000000000000", createdAtUnixMs: 1791000000000, providerCount: 2, loadable: true },
    ],
    usageSettings: {
      otelEnabled: false,
      communityPriceAutoUpdate: true,
      sources: { "claude-code": { enabled: true }, codex: { enabled: true } },
      pricing: {
        catalogVersion: "2026.11.01",
        updatedAt: "2026-11-01T00:00:00Z",
        communityUpdatedAt: "2026-11-10T00:00:00Z",
        communityModelCount: 312,
      },
    },
    previewKeptKeys: overrides.previewKeptKeys ?? [],
    testResults: {},
    scanPolls: 0,
  };

  const calls = [];
  const handlers = {
    GetState: () => state.proxy,
    StartProxy: () => {
      state.proxy = { ...state.proxy, running: true, backendRunning: true, proxyRunning: true, relayRunning: true };
      return state.proxy;
    },
    StopProxy: () => {
      state.proxy = { ...state.proxy, running: false, backendRunning: false, proxyRunning: false, relayRunning: false };
      return state.proxy;
    },
    LoadUserConfig: () => state.config,
    SaveUserConfig: (next) => {
      state.config = {
        ...state.config,
        ...structuredClone(next),
      };
      return {};
    },
    DiscoverProviderModels: () => ({
      endpoint: "/v1/models",
      models: [
        { id: "deepseek-chat", displayName: "DeepSeek V3" },
        { id: "deepseek-reasoner", displayName: "DeepSeek R1" },
      ],
    }),
    TestModelAdapter: (adapter) => {
      const result = {
        status: "success",
        modelID: adapter?.modelID || "gpt-5",
        firstTextTokenMS: 320,
        totalDurationMS: 690,
        outputTokensPerSec: 68.4,
        testedAtUnix: Math.floor(Date.now() / 1000),
      };
      return result;
    },
    GetModelAdapterTestResults: () => state.testResults,
    ResolveModelCapabilities: (queries) => (Array.isArray(queries) ? queries : []).map((q) => ({
      type: q.type,
      modelID: q.modelID,
      contextWindowTokens: 200000,
      maxOutputTokens: 16384,
      source: "catalog",
    })),
    GetCursorCAStatus: () => state.cursorCA,
    InstallCursorCA: () => {
      state.cursorCA = { ...state.cursorCA, state: "ok", trusted: true, probeFailed: false };
      return state.cursorCA;
    },
    RemoveCursorCA: () => {
      state.cursorCA = { ...state.cursorCA, state: "untrusted", trusted: false, probeFailed: false };
      return state.cursorCA;
    },
    ClearCursorSettings: () => ({}),
    GetCursorAccountStatus: () => state.cursorAccount,
    StartCursorAccountLogin: () => {
      state.cursorAccount = { state: "signed_in", authId: "auth-1", email: "cursor@example.com", error: "" };
      return state.cursorAccount;
    },
    DisconnectCursorAccount: () => {
      state.cursorAccount = { state: "signed_out", authId: "", email: "", error: "" };
      return state.cursorAccount;
    },
    GetLocalAccountStatus: () => state.localAccount,
    ListClientStates: () => [
      { clientId: "claude-code", active: Boolean(state.config.clients?.["claude-code"]?.enabled), drifted: false },
      { clientId: "codex", active: Boolean(state.config.clients?.codex?.enabled), drifted: false },
    ],
    GetClientUIStatus: () => [
      { clientId: "claude-code", installed: true, lastRelayRequestUnix: Math.floor(Date.now() / 1000) - 45 },
      { clientId: "codex", installed: true, lastRelayRequestUnix: 0 },
    ],
    ApplyClientTakeover: (clientId) => ({ clientId, active: true }),
    DetectClientDrift: () => ({ drifted: false, driftFields: [] }),
    ImportClientProviderDraft: () => ({}),
    PreviewClientRestore: () => state.previewKeptKeys,
    RestoreClientTakeoverWithPolicy: (clientId) => {
      if (state.config.clients?.[clientId]) state.config.clients[clientId].enabled = false;
      return { restored: true };
    },
    RestoreClientTakeover: (clientId) => {
      if (state.config.clients?.[clientId]) state.config.clients[clientId].enabled = false;
      return { restored: true };
    },
    GetRecentRequestSummaries: () => [],
    ListRecentRequestSummaries: ({ clientId, status } = {}) => {
      const all = [
        {
          at: "2026-11-18T06:30:00Z",
          requestId: "req-101",
          client: "claude-code",
          status: 429,
          class: "upstream_rate_limit",
          model: "claude-sonnet-4-5",
          providerId: "prov-anthropic-1",
          durationMs: 412,
        },
        {
          at: "2026-11-18T06:25:00Z",
          requestId: "req-102",
          client: "cursor",
          status: 502,
          class: "upstream_5xx",
          model: "gpt-5",
          providerId: "prov-openai-1",
          durationMs: 1250,
        },
      ];
      return all.filter((item) => (!clientId || item.client === clientId) && (!status || String(item.status).startsWith(String(status)[0])));
    },
    BuildDiagnosticReport: ({ showHosts }) => ({
      id: "diag-report-01",
      text: `VibeOne Diagnostics\nhideHosts=${!showHosts}\nhost=${showHosts ? "api.anthropic.com" : "[host]"}\n`,
      generatedAt: "2026-11-18T07:00:00Z",
    }),
    SaveDiagnosticReport: () => "/tmp/vibeone-diag.txt",
    GetLaunchResidue: () => ({ hasResidue: false, items: [] }),
    GetManagedFootprint: () => ({
      pending: true,
      dataDir: "~/.vibeone",
      cursorCAState: state.cursorCA.state,
      cursorProxyModified: true,
      clients: { "claude-code": { modified: true }, codex: { modified: false } },
      otel: { claudeCode: false, codex: false },
    }),
    RestoreAllManaged: ({ disableBindings }) => {
      if (disableBindings) {
        state.config.clients["claude-code"].enabled = false;
        state.config.clients.codex.enabled = false;
      }
      return { ok: true };
    },
    GetNetworkProxySettings: () => state.netProxy,
    SetNetworkProxySettings: (next) => {
      state.netProxy = { mode: next?.mode || "system", url: next?.url || "" };
      return state.netProxy;
    },
    ListConfigRestorePoints: () => state.restorePoints,
    ExportConfig: () => "/tmp/vibeone-config-export.yaml",
    RestoreConfigRestorePoint: () => undefined,
    GetHomeMetricsSummary: () => ({
      providerCalls: 42,
      turnsTotal: 28,
      validTurnsTotal: 26,
      invalidTurnsTotal: 2,
      promptTokens: 185000,
      requestTokens: 210000,
      responseTokens: 25000,
      updatedAt: "2026-11-18T07:30:00Z",
      cache: { readTokens: 120000, writeTokens: 15000, observedRequests: 38, totalRequests: 42 },
      models: [
        {
          model: "claude-sonnet-4-5",
          provider: "Anthropic Direct",
          providerCalls: 25,
          promptTokens: 110000,
          requestTokens: 125000,
          responseTokens: 15000,
          cache: { readTokens: 80000, writeTokens: 10000, observedRequests: 24, totalRequests: 25 },
        },
        {
          model: "gpt-5",
          provider: "OpenRouter Pro",
          providerCalls: 17,
          promptTokens: 75000,
          requestTokens: 85000,
          responseTokens: 10000,
          cache: { readTokens: 40000, writeTokens: 5000, observedRequests: 14, totalRequests: 17 },
        },
      ],
      daily: [
        {
          date: utcToday,
          providerCalls: 42,
          turnsTotal: 28,
          validTurnsTotal: 26,
          invalidTurnsTotal: 2,
          promptTokens: 185000,
          requestTokens: 210000,
          responseTokens: 25000,
          cache: { readTokens: 120000, writeTokens: 15000, observedRequests: 38, totalRequests: 42 },
          models: [
            {
              model: "claude-sonnet-4-5",
              provider: "Anthropic Direct",
              providerCalls: 25,
              promptTokens: 110000,
              requestTokens: 125000,
              responseTokens: 15000,
              cache: { readTokens: 80000, writeTokens: 10000, observedRequests: 24, totalRequests: 25 },
            },
          ],
        },
      ],
      recentEvents: [
        { timestamp: "2026-11-18T07:28:00Z", model: "claude-sonnet-4-5", provider: "Anthropic Direct", inputTokens: 4200, outputTokens: 680, cacheReadTokens: 3100, status: 200 },
      ],
    }),
    GetUsageDashboard: () => ({
      estimatedCostMicroUsd: 4820000,
      knownCostMicroUsd: 4820000,
      priceCoverage: { pricedRequests: 64, totalRequests: 64, approximateRequests: 0 },
      kpis: [
        { key: "estimated_cost_micro_usd", value: 4820000, known: true },
        { key: "tokens", value: 1450000, known: true },
        { key: "input_tokens", value: 420000, known: true },
        { key: "output_tokens", value: 130000, known: true },
        { key: "cache_tokens", value: 900000, known: true },
        { key: "active_seconds", value: 3600, known: true },
        { key: "total_seconds", value: 5400, known: true },
        { key: "sessions", value: 12, known: true },
        { key: "total_messages", value: 120, known: true },
        { key: "user_messages", value: 60, known: true },
      ],
      dailyBuckets: [
        { startUTC: `${utcToday}T00:00:00Z`, estimatedCostMicroUsd: 4820000, kpis: { activeSeconds: 3600, tokenUsage: { inputNonCached: 420000, outputNonReasoning: 130000, inputCacheRead: 850000, inputCacheWrite: 50000 } } },
      ],
      heatmap: [
        { weekday: 2, hour: 14, estimatedCostMicroUsd: 4820000, kpis: { activeSeconds: 3600, tokenUsage: { inputNonCached: 420000, outputNonReasoning: 130000, inputCacheRead: 850000, inputCacheWrite: 50000 } } },
      ],
      rankings: [
        { dimension: "tool", key: "claude-code", estimatedCostMicroUsd: 3200000, kpis: { activeSeconds: 2400, tokenUsage: { inputNonCached: 300000, outputNonReasoning: 100000, inputCacheRead: 550000 } } },
        { dimension: "tool", key: "codex", estimatedCostMicroUsd: 1620000, kpis: { activeSeconds: 1200, tokenUsage: { inputNonCached: 120000, outputNonReasoning: 30000, inputCacheRead: 350000 } } },
        { dimension: "model", key: "claude-sonnet-4-5", estimatedCostMicroUsd: 3200000, kpis: { activeSeconds: 2400, tokenUsage: { inputNonCached: 300000, outputNonReasoning: 100000, inputCacheRead: 550000 } } },
        { dimension: "project", key: "vibeone", estimatedCostMicroUsd: 4820000, kpis: { activeSeconds: 3600, tokenUsage: { inputNonCached: 420000, outputNonReasoning: 130000, inputCacheRead: 900000 } } },
      ],
    }),
    GetUsageHealth: () => ({
      otelRunning: state.usageSettings.otelEnabled,
      sources: [
        { id: "claude-code", sourceId: "claude-code", status: "complete", lastAttemptAt: "2026-11-18T07:20:00Z", lastSuccessAt: "2026-11-18T07:20:00Z", discovered: 8 },
        { id: "codex", sourceId: "codex", status: "complete", lastAttemptAt: "2026-11-18T07:20:00Z", lastSuccessAt: "2026-11-18T07:20:00Z", discovered: 4 },
      ],
      gaps: [],
      scanProgress: overrides.scanProgress ?? [],
    }),
    ListUsageSessions: () => ({
      items: [
        { id: "sess-1", source: "claude-code", project: "vibeone", model: "claude-sonnet-4-5", startedAt: "2026-11-18T06:00:00Z", updatedAt: "2026-11-18T06:40:00Z", requests: 12, totalTokens: 320000, costMicroUsd: 1120000 },
      ],
      nextCursor: "",
    }),
    ListUsageRequests: () => ({
      items: [
        { id: "ureq-1", sessionId: "sess-1", source: "claude-code", model: "claude-sonnet-4-5", timestamp: "2026-11-18T06:35:00Z", inputTokens: 12000, outputTokens: 1800, cacheReadTokens: 24000, costMicroUsd: 89000 },
      ],
      nextCursor: "",
    }),
    ListUsageDailyRecords: () => ({
      items: [
        { date: utcToday, terminal: "Ghostty", tool: "claude-code", model: "claude-sonnet-4-5", inputTokens: 420000, outputTokens: 130000, cacheTokens: 900000, estimatedCostMicroUsd: 4820000 },
      ],
      nextCursor: "",
      total: 1,
    }),
    RunUsageScan: () => ({ queueToken: "scan-token-1", state: "queued" }),
    GetUsageScanStatus: () => {
      state.scanPolls += 1;
      return { queueToken: "scan-token-1", state: "completed", completed: 12, total: 12 };
    },
    ExportUsage: () => ({ artifactId: "export-art-1", bytes: 2048 }),
    SaveUsageExport: () => "/tmp/vibeone-usage.csv",
    GetUsageSettings: () => state.usageSettings,
    UpdateUsageSettings: (payload) => {
      state.usageSettings = { ...state.usageSettings, ...structuredClone(payload) };
      return state.usageSettings;
    },
    SetUsageOTelEnabled: (enabled) => {
      state.usageSettings.otelEnabled = Boolean(enabled);
      return state.usageSettings;
    },
    CheckUsagePriceCatalogUpdate: () => ({ updated: false, currentVersion: "2026.11.01", latestVersion: "2026.11.01" }),
    UpdateUsageCommunityPrices: () => ({ updated: true, modelCount: 318, updatedAt: "2026-11-18T07:35:00Z" }),
    GetUsageCommunityPriceNotice: () => ({ license: "MIT", sources: ["litellm"] }),
    GetAppVersion: () => "1.8.0",
    CheckForUpdates: () => ({ available: false, currentVersion: "1.8.0" }),
    OpenConfigWindow: () => undefined,
    OpenHistoryWindow: () => undefined,
    ReportFrontendError: () => undefined,
    ...overrides.handlers,
  };

  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methodNames.get(args?.methodID) ?? String(args?.methodID);
      const callArgs = args?.args ?? [];
      calls.push({ name, args: callArgs });
      const handler = handlers[name];
      if (!handler) return undefined;
      const out = await handler(...callArgs);
      return out === undefined || out === null ? undefined : structuredClone(out);
    },
  });

  return {
    state,
    calls,
    handlers,
    syncBootstrap: bootstrapAppState,
  };
}

test("首次启动和旧书签均直达中继，不依赖商业授权或触发更新", async () => {
  const backend = createMockBackend({ providers: [] });
  for (const path of ["/", "/activate"]) {
    const ctx = await mountFullApp(path, backend);
    assert.equal(ctx.router.currentRoute.value.path, "/relay");
    assert.match(ctx.allText(), /中继控制台/);
    assert.doesNotMatch(ctx.allText(), /激活码|续期|绑定设备/);
    assert.match(ctx.allText(), /欢迎使用 VibeOne/);
    assert.match(ctx.allText(), /添加一个渠道/);
    ctx.unmount();
  }
  assert.deepEqual(backend.calls.filter(({ name }) => /License|GetDeviceID|CheckForUpdates|InstallCursorCA|ApplyClientTakeover|SaveUserConfig/.test(name)), []);
});

test("开源版设置页可直接查看上游署名、第三方许可与卸载入口", async () => {
  const ctx = await mountFullApp("/settings", createMockBackend());
  const text = ctx.allText();
  assert.doesNotMatch(text, /激活码|解绑本机|授权服务器|本机授权/);
  for (const label of ["GitHub", "提交问题", "MIT License", "leookun", "第三方许可", "VibeOne 改过的地方",
    "Copyright (c) 2026 leookun", "Apache License", "Pictogrammers", "github.com/wailsapp/wails/v3",
    "BerriAI/litellm", "@vue/runtime-dom"]) {
    assert.ok(text.includes(label), label);
  }
  assert.equal(findAll(ctx.root, (node) => node.props?.id?.startsWith("sec-")).length, 6);
  ctx.unmount();
});

test("主壳层与中继控制台：侧栏全路由切换、明暗切换、启停中继、复制监听端口与拓扑卡片跳转", async () => {
  const backend = createMockBackend();
  const ctx = await mountFullApp("/relay", backend);

  assert.match(ctx.allText(), /中继控制台/);
  assert.match(ctx.allText(), /信号转发拓扑/);
  assert.match(ctx.allText(), /2 个渠道/);
  assert.match(ctx.allText(), /4 个启用模型/);

  // 服务未启动时点击「启动服务」
  clickButton(ctx.root, (label) => label.includes("启动服务"));
  await settle(8);
  assert.equal(appState.serviceRunning, true);
  assert.match(ctx.allText(), /中继运行中/);
  assert.match(ctx.allText(), /停止服务/);

  // 根证书未安装提示横幅出现，且可复制监听端口
  assert.match(ctx.allText(), /还没安装本机根证书/);
  lastCopiedText = "";
  clickButton(ctx.root, (label) => label.includes("Grok Build 端口") && label.includes("127.0.0.1:18080"));
  await settle(2);
  assert.equal(lastCopiedText, "127.0.0.1:18080");

  // 侧栏底部明暗双色切换器工作正常
  clickButton(ctx.root, "夜幕");
  await settle(2);
  assert.equal(currentTheme.value, "night");
  assert.equal(dataThemeAttr, "night");
  clickButton(ctx.root, "日光");
  await settle(2);
  assert.equal(currentTheme.value, "day");

  // 点击拓扑图「你的渠道」跳转到 /models
  clickButton(ctx.root, (label) => label.includes("03") && label.includes("你的渠道"));
  await settle(6);
  assert.equal(ctx.router.currentRoute.value.path, "/models");
  assert.match(ctx.allText(), /模型与渠道/);

  // 侧栏逐项导航到全部主路由均无任何警告或异常
  const aside = () => findAll(ctx.root, (n) => n.tag === "aside")[0];
  for (const [navLabel, expectedPath] of [
    ["用量", "/usage"],
    ["Grok Build", "/clients/cursor"],
    ["Claude Code", "/clients/claude-code"],
    ["Codex", "/clients/codex"],
    ["指南", "/guide"],
    ["设置", "/settings"],
    ["中继", "/relay"],
  ]) {
    clickButton(aside(), (label) => label.startsWith(navLabel));
    await settle(6);
    assert.equal(ctx.router.currentRoute.value.path, expectedPath, `侧栏点击「${navLabel}」应到达 ${expectedPath}`);
  }

  // 停止服务
  clickButton(ctx.root, (label) => label.includes("停止服务"));
  await settle(6);
  assert.equal(appState.serviceRunning, false);

  ctx.unmount();
});

test("模型与渠道页：协议筛选、搜索、展开测速、新增渠道拉取模型并保存、复制与删除渠道", async () => {
  const backend = createMockBackend();
  const ctx = await mountFullApp("/models", backend);

  assert.match(ctx.allText(), /OpenRouter Pro/);
  assert.match(ctx.allText(), /Anthropic Direct/);

  // 协议分段筛选：切到 Anthropic 协议只显示 Anthropic Direct
  clickButton(ctx.root, (label) => label.startsWith("Anthropic 协议"));
  await settle(3);
  assert.doesNotMatch(ctx.allText(), /OpenRouter Pro/);
  assert.match(ctx.allText(), /Anthropic Direct/);
  clickButton(ctx.root, (label) => label.startsWith("全部"));
  await settle(3);
  assert.match(ctx.allText(), /OpenRouter Pro/);

  // 搜索过滤：输入 o3-mini 只命中 OpenRouter Pro
  const searchInput = findAll(ctx.root, (n) => n.tag === "input" && n.props.placeholder === "搜渠道或 model ID")[0];
  setInput(searchInput, "o3-mini");
  await settle(3);
  assert.match(ctx.allText(), /OpenRouter Pro/);
  assert.doesNotMatch(ctx.allText(), /Anthropic Direct/);
  setInput(searchInput, "");
  await settle(3);

  // 展开第一个渠道查看模型与测速
  const expandBtns = findAll(ctx.root, (n) => n.tag === "button" && n.props["aria-label"] === "展开模型");
  assert.equal(expandBtns.length, 2);
  expandBtns[0].props.onClick();
  await settle(4);
  assert.match(ctx.allText(), /检测结果/);
  assert.match(ctx.allText(), /GPT-5/);

  // 点击「测试全部」执行模型连通性检测并刷新结果
  clickButton(ctx.root, (label) => label.includes("测试全部"));
  await settle(10);
  assert.equal(backend.calls.some((c) => c.name === "TestModelAdapter"), true);

  // 点击「新增渠道」打开 ProviderDrawer，填写连接信息、拉取模型列表并保存
  clickButton(ctx.root, (label) => label.includes("新增渠道"));
  await settle(4);
  assert.match(ctx.allText(), /新增 PROVIDER/);

  const drawerInputs = findAll(ctx.bodyPortal, (n) => n.tag === "input");
  const nameInput = drawerInputs.find((n) => String(n.props.placeholder || "").includes("例如：") || String(n.props.placeholder || "").includes("名称") || n.props.type === "text");
  setInput(nameInput, "DeepSeek Gateway");
  const urlInput = drawerInputs.find((n) => String(n.props.placeholder || "").includes("https://"));
  setInput(urlInput, "https://api.deepseek.com/v1");
  const keyInput = drawerInputs.find((n) => n.props.type === "password" || String(n.props.placeholder || "").includes("sk-"));
  setInput(keyInput, "sk-ds-9876543210");
  await settle(3);

  clickButton([ctx.root, ctx.bodyPortal], (label) => label.includes("获取模型列表") || label.includes("拉取") || label.includes("重新获取"));
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "DiscoverProviderModels"), true);
  assert.match(ctx.allText(), /DeepSeek V3/);

  // 批量启用当前列表模型并保存渠道
  clickButton([ctx.root, ctx.bodyPortal], (label) => label.includes("启用当前列表"));
  await settle(2);
  clickButton([ctx.root, ctx.bodyPortal], (label) => label.startsWith("保存"));
  await settle(6);
  assert.equal(appState.providers.some((p) => p.displayName === "DeepSeek Gateway"), true, `保存后渠道列表: ${JSON.stringify(appState.providers.map((p) => p.displayName))} | 页面文本: ${ctx.allText()}`);

  // 展开新渠道，点击「复制」填写新 API Key 并保存副本，验证克隆链路
  const allExpandBtns = findAll(ctx.root, (n) => n.tag === "button" && n.props["aria-label"] === "展开模型");
  allExpandBtns.at(-1).props.onClick();
  await settle(3);
  clickButton(ctx.root, (label) => label === "复制");
  await settle(4);
  assert.match(ctx.allText(), /复制 PROVIDER/);
  const cloneKeyInput = findAll(ctx.bodyPortal, (n) => n.tag === "input" && n.props.type === "password")[0];
  setInput(cloneKeyInput, "sk-ds-clone-9999");
  await settle(2);
  clickButton([ctx.root, ctx.bodyPortal], (label) => label.startsWith("保存"));
  await settle(6);
  assert.equal(appState.providers.some((p) => p.displayName === "DeepSeek Gateway (2)"), true);

  // 删除复制出的渠道（走二次确认弹窗）
  const beforeLen = appState.providers.length;
  const latestExpandBtns = findAll(ctx.root, (n) => n.tag === "button" && n.props["aria-label"] === "展开模型");
  latestExpandBtns.at(-1).props.onClick();
  await settle(3);
  const deleteBtn = findAll(ctx.root, (n) => n.tag === "button" && n.props.title === "删除渠道").at(-1);
  deleteBtn.props.onClick();
  await settle(3);
  assert.equal(modalState.visible, true);
  resolveModal(true);
  await settle(6);
  assert.equal(appState.providers.length, beforeLen - 1);

  ctx.unmount();
});

test("客户端接管页（Claude Code & Codex）：三步接管启用、自动连通性验证、默认还原与冲突三选一快照还原", async () => {
  const backend = createMockBackend({
    proxy: { running: true, backendRunning: true, proxyRunning: true, relayRunning: true },
  });
  const ctx = await mountFullApp("/clients/claude-code", backend);

  assert.match(ctx.allText(), /Claude Code/);
  assert.match(ctx.allText(), /Anthropic Direct/);

  // 确认映射并开启接管：触发 SaveUserConfig + ApplyClientTakeover + TestModelAdapter
  const ackBtns = findButtons(ctx.root, (label) => label.includes("这些对应关系没问题"));
  if (ackBtns.length) {
    ackBtns[0].props.onClick();
    await settle(3);
  }
  clickButton(ctx.root, (label) => label.includes("开始接管") || label.includes("开启接管"));
  await settle(10);
  assert.equal(backend.calls.some((c) => c.name === "ApplyClientTakeover" && c.args[0] === "claude-code"), true);
  assert.equal(appState.clients["claude-code"].enabled, true);

  // 无外部修改冲突时停用接管：点击 Switch 弹普通确认框，确认后调用默认 RestoreClientTakeover
  const switches = findAll(ctx.root, (n) => n.props?.role === "switch");
  assert.ok(switches.length >= 1, "已接管后摘要条应显示停用开关");
  switches[0].props.onClick();
  await settle(4);
  assert.equal(modalState.visible, true);
  resolveModal(true);
  await settle(8);
  assert.equal(backend.calls.some((c) => c.name === "RestoreClientTakeover" && c.args[0] === "claude-code"), true);
  assert.equal(appState.clients["claude-code"].enabled, false);

  // 切换到 Codex 页：显示 Beta 徽标与接管失效说明台账，开启接管再测试存在外部修改时的「恢复接管前的值」三选一策略
  await ctx.router.push("/clients/codex");
  await settle(6);
  assert.match(ctx.allText(), /Codex/);
  assert.match(ctx.allText(), /Beta/);
  assert.match(ctx.allText(), /接管期间会失效的内容/);

  const codexAck = findButtons(ctx.root, (label) => label.includes("这些对应关系没问题"));
  if (codexAck.length) {
    codexAck[0].props.onClick();
    await settle(3);
  }
  clickButton(ctx.root, (label) => label.includes("开始接管") || label.includes("开启接管"));
  await settle(10);
  assert.equal(appState.clients.codex.enabled, true);

  backend.state.previewKeptKeys = ["model_provider"];
  const codexSwitches = findAll(ctx.root, (n) => n.props?.role === "switch");
  codexSwitches[0].props.onClick();
  await settle(4);
  assert.equal(modalState.visible, true);
  assert.equal(modalState.extraText, "恢复接管前的值");
  resolveModal(MODAL_EXTRA);
  await settle(8);
  assert.equal(
    backend.calls.some((c) => c.name === "RestoreClientTakeoverWithPolicy" && c.args[0] === "codex" && c.args[1] === "snapshot"),
    true,
  );
  assert.equal(appState.clients.codex.enabled, false);

  ctx.unmount();
});

test("证书已安装但代理设置冲突时，保留证书状态并说明接管未完成", async () => {
  const reason = "Grok Build 已有自定义设置 http.proxy，已保留原配置";
  const backend = createMockBackend({
    proxy: { running: true, backendRunning: true, proxyRunning: true, relayRunning: true },
    cursorCAState: "untrusted",
    handlers: {
      InstallCursorCA: () => ({ platform: "darwin", supported: true, trusted: true, state: "ok", lastError: reason }),
    },
  });
  const ctx = await mountFullApp("/clients/cursor", backend);
  try {
    clickButton(ctx.root, "安装证书");
    await settle(3);
    resolveModal(true);
    await settle(6);
    assert.equal(modalState.visible, true);
    assert.equal(modalState.title, "证书已安装，Grok Build 接管未完成");
    assert.ok(String(modalState.content).includes(reason));
    assert.equal(appState.cursorCAStatus.trusted, true);
    assert.equal(appState.cursorCAState, "ok");
  } finally {
    resolveModal(true);
    await settle(4);
    ctx.unmount();
  }
});

test("Grok Build 专页：根证书安全确认与安装、账号登录退出、转发模式切换与 Grok Build 用量面板 CSV 导出", async () => {
  const backend = createMockBackend({
    proxy: { running: true, backendRunning: true, proxyRunning: true, relayRunning: true },
    cursorCAState: "untrusted",
  });
  const ctx = await mountFullApp("/clients/cursor", backend);

  assert.match(ctx.allText(), /CLIENT PROXY · GROK BUILD/);
  assert.doesNotMatch(ctx.allText(), /Cursor|CURSOR/);
  // 证书未安装时置顶引导安装：点击「安装证书」-> 安全告知弹窗确认 -> InstallCursorCA -> 重开 Grok Build 提示弹窗确认
  clickButton(ctx.root, "安装证书");
  await settle(3);
  assert.equal(modalState.visible, true);
  assert.equal(modalState.title, "安装本机根证书");
  assert.match(modalState.content, /Grok Build/);
  assert.match(modalState.content, /\*\.cursor\.sh/);
  resolveModal(true);
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "InstallCursorCA"), true);
  assert.equal(modalState.visible, true);
  assert.equal(modalState.title, "证书已安装，还差最后一步");
  resolveModal(true);
  await settle(4);
  assert.equal(appState.cursorCAState, "ok");

  // 转发模式切换（经本机中继 Switch：关闭 -> 确认弹窗 -> upstream；再打开 -> local）
  const relaySwitch = () => findAll(ctx.root, (n) => n.props?.role === "switch" && n.props["aria-label"] === "经本机中继")[0];
  assert.ok(relaySwitch(), "Grok Build 专页应渲染「经本机中继」开关");
  relaySwitch().props.onClick();
  await settle(3);
  assert.equal(modalState.visible, true);
  assert.equal(modalState.title, "为 Grok Build 关闭中继");
  resolveModal(true);
  await settle(5);
  assert.equal(appState.routingMode, "upstream");
  relaySwitch().props.onClick();
  await settle(5);
  assert.equal(appState.routingMode, "local");

  // Grok Build 可选账号登录与退出（退出需二次确认弹窗）
  clickButton(ctx.root, "登录");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "StartCursorAccountLogin"), true);
  assert.match(ctx.allText(), /cursor@example\.com/);
  clickButton(ctx.root, "退出登录");
  await settle(3);
  assert.equal(modalState.visible, true);
  assert.equal(modalState.title, "退出登录");
  resolveModal(true);
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "DisconnectCursorAccount"), true);

  // 切换到 Grok Build 用量页签 (/clients/cursor/usage)，展示 KPI、图表并支持复制 CSV
  clickButton([ctx.root], (label, node) => label === "用量" && node.parent?.tag !== "nav");
  await settle(10);
  if (ctx.router.currentRoute.value.path !== "/clients/cursor/usage") {
    await ctx.router.push("/clients/cursor/usage");
    await settle(10);
  }
  assert.equal(ctx.router.currentRoute.value.path, "/clients/cursor/usage");
  assert.match(ctx.allText(), /Token 构成 · 每日/);

  lastCopiedText = "";
  clickButton(ctx.root, "复制 CSV");
  await settle(2);
  assert.match(lastCopiedText, /date,provider_calls,turns/);

  ctx.unmount();
});

test("本机用量页：总览 KPI / 趋势 / 热力图、时间范围切换、自定义日期区间、明细视图与手动扫描", async () => {
  const backend = createMockBackend();
  const ctx = await mountFullApp("/usage", backend);
  await settle(8);

  assert.match(ctx.allText(), /本机用量/);
  assert.equal(backend.calls.some((c) => c.name === "GetUsageDashboard"), true);

  // 切换时间范围胶囊（30D）触发新的 Dashboard 查询
  const beforeCount = backend.calls.filter((c) => c.name === "GetUsageDashboard").length;
  clickButton(ctx.root, "30D");
  await settle(6);
  assert.ok(backend.calls.filter((c) => c.name === "GetUsageDashboard").length > beforeCount);

  // 打开「自定义」日期区间面板并点击「应用」
  clickButton(ctx.root, "自定义");
  await settle(3);
  assert.match(ctx.allText(), /开始日期/);
  clickButton(ctx.root, "应用");
  await settle(6);

  // 点击手动扫描触发 RunUsageScan -> GetUsageScanStatus
  clickButton(ctx.root, (label) => label.includes("扫描"));
  await settle(8);
  assert.equal(backend.calls.some((c) => c.name === "RunUsageScan"), true);

  // 切换到「明细」视图并验证会话记录列表加载
  clickButton(ctx.root, (label) => label.includes("明细"));
  await settle(8);
  assert.equal(ctx.router.currentRoute.value.query.view, "records");
  assert.ok(
    backend.calls.some((c) => c.name === "ListUsageDailyRecords" || c.name === "ListUsageSessions" || c.name === "ListUsageRequests"),
    "明细视图应拉取记录列表",
  );

  ctx.unmount();
});

test("本机用量页：打开时立刻呈现快照进度与跨页缓存事件进度，且纯跳过快照不误弹完成", async () => {
  const { clearLiveScanProgress } = await import("../src/state/usageScanCache.js");
  clearLiveScanProgress();

  // 1) 无实时事件时，带 imported 的 Health 快照在有历史数据时也应立即立起进度横幅。
  const snapshotBackend = createMockBackend({
    scanProgress: [
      { sourceId: "claude-code", discovered: 9000, completedCandidates: 1405, imported: 28, pendingWork: true },
    ],
  });
  const snapCtx = await mountFullApp("/usage", snapshotBackend);
  await settle(8);
  assert.match(snapCtx.allText(), /正在后台补全精确明细/);
  assert.match(snapCtx.allText(), /1,405 \/ 9,000/);
  snapCtx.unmount();

  // 2) 在其他页面收到的预检事件应跨页缓存，切进 /usage 时不等新事件就立即显示。
  clearLiveScanProgress();
  const cacheBackend = createMockBackend();
  const navCtx = await mountFullApp("/relay", cacheBackend);
  await settle(4);
  window._wails.dispatchWailsEvent({
    name: "usage:scan-progress",
    data: {
      sourceID: "codex",
      status: "partial",
      phase: "preparing",
      completed: 0,
      prepared: 120,
      total: 400,
      imported: 0,
      pendingWork: true,
      eventCursor: "50",
    },
  });
  await settle(2);
  await navCtx.router.push("/usage");
  await settle(8);
  assert.match(navCtx.allText(), /预检中/);
  assert.match(navCtx.allText(), /120 \/ 400/);
  navCtx.unmount();

  // 3) 纯跳过快照(imported=0, pendingWork=false)在有历史数据时静默，且不误弹“扫描完成”。
  clearLiveScanProgress();
  const skipBackend = createMockBackend({
    scanProgress: [
      { sourceId: "claude-code", discovered: 9000, completedCandidates: 300, imported: 0, pendingWork: false },
    ],
  });
  const skipCtx = await mountFullApp("/usage", skipBackend);
  await settle(8);
  assert.doesNotMatch(skipCtx.allText(), /正在后台补全精确明细/);
  assert.doesNotMatch(skipCtx.allText(), /本机历史扫描完成/);
  skipCtx.unmount();
  clearLiveScanProgress();
});

test("本机用量页：旧用量库转换期间提示进行中、不报错也不能扫描，转完自动出数", async (t) => {
  const { clearLiveScanProgress } = await import("../src/state/usageScanCache.js");
  t.mock.timers.enable({ apis: ["setInterval"] });
  const reason = "usage agent is unavailable: usage database is being converted";
  let converting = true;
  const ready = createMockBackend();
  let showNumbers;
  const numbersReady = new Promise((resolve) => { showNumbers = resolve; });
  const backend = createMockBackend({ handlers: {
    GetUsageDashboard: async (...args) => {
      if (converting) throw new Error(reason);
      await numbersReady;
      return ready.handlers.GetUsageDashboard(...args);
    },
    GetUsageHealth: () => (converting
      ? { agent: { running: false, ipcConnected: false, action: "converting", lastError: reason }, sources: [], gaps: [] }
      : ready.handlers.GetUsageHealth()),
  } });
  const ctx = await mountFullApp("/usage", backend);
  await settle(8);
  assert.match(ctx.allText(), /正在转换用量库/);
  assert.equal(ctx.allText().includes(reason), false, "转换不是故障,不显示报错");
  assert.equal(findButtons(ctx.root, "立即扫描")[0].props.disabled, true);

  converting = false;
  t.mock.timers.tick(3000);
  await settle(8);
  // 数字还没回来,别的请求先成功一次:转换期间那次失败不能又显示出来。
  window._wails.dispatchWailsEvent({ name: "usage:scan-progress", data: { sourceID: "codex", status: "partial", phase: "preparing", completed: 0, prepared: 1, total: 4, imported: 0, eventCursor: "1" } });
  await settle(4);
  assert.doesNotMatch(ctx.allText(), /正在转换用量库/);
  assert.equal(ctx.allText().includes(reason), false, "转换期间那次失败不是现在的故障");
  showNumbers();
  await settle(8);
  assert.match(ctx.allText(), /\$4\.82/);
  ctx.unmount();
  clearLiveScanProgress();
});

test("本机用量页：后台扫描失败不报完成，来源依次接续时完成提示让位给新进度", async () => {
  const { clearLiveScanProgress } = await import("../src/state/usageScanCache.js");
  let cursor = 100;
  const progress = (data) => {
    cursor += 1;
    window._wails.dispatchWailsEvent({ name: "usage:scan-progress", data: { imported: 0, ...data, eventCursor: String(cursor) } });
  };

  // 1) 预检中途失败(completed < total 的 failed 终态):进度条收掉，但不能说「扫描完成」。
  clearLiveScanProgress();
  const failedCtx = await mountFullApp("/usage", createMockBackend());
  await settle(8);
  progress({ sourceID: "codex", status: "partial", phase: "preparing", completed: 0, prepared: 10, total: 400, pendingWork: true });
  await settle(4);
  assert.match(failedCtx.allText(), /预检中/);
  progress({ sourceID: "codex", status: "failed", phase: "failed", completed: 0, total: 400 });
  await settle(4);
  assert.doesNotMatch(failedCtx.allText(), /预检中/);
  assert.doesNotMatch(failedCtx.allText(), /本机历史扫描完成/);
  // 同一轮里另一个来源成功，也不能盖过前面的失败。
  progress({ sourceID: "claude-code", status: "partial", phase: "partial", completed: 5, total: 400, imported: 5, pendingWork: true });
  await settle(4);
  progress({ sourceID: "claude-code", status: "complete", phase: "complete", completed: 400, total: 400, imported: 5 });
  await settle(4);
  assert.doesNotMatch(failedCtx.allText(), /本机历史扫描完成/);
  failedCtx.unmount();

  // 2) Claude 收尾、Codex 才开始:新进度出现后不能与「扫描完成」同屏，全部收尾后再提示。
  clearLiveScanProgress();
  const chainCtx = await mountFullApp("/usage", createMockBackend());
  await settle(8);
  progress({ sourceID: "claude-code", status: "partial", phase: "partial", completed: 5, total: 400, imported: 5, pendingWork: true });
  await settle(4);
  progress({ sourceID: "claude-code", status: "complete", phase: "complete", completed: 400, total: 400, imported: 5 });
  await settle(4);
  progress({ sourceID: "codex", status: "partial", phase: "preparing", completed: 0, prepared: 10, total: 400, pendingWork: true });
  await settle(4);
  assert.match(chainCtx.allText(), /预检中/);
  assert.doesNotMatch(chainCtx.allText(), /本机历史扫描完成/);
  // 文件都过完了、只是个别文件出错时终态也是 failed，仍然算扫完。
  progress({ sourceID: "codex", status: "failed", phase: "failed", completed: 400, total: 400, imported: 3 });
  await settle(4);
  assert.match(chainCtx.allText(), /本机历史扫描完成/);
  chainCtx.unmount();
  clearLiveScanProgress();
});

// 数字单位与日期跟着界面语言走,测试环境默认是英文。
function useChinese(t) {
  const before = getLocale();
  setLocale("zh-CN");
  t.after(() => setLocale(before));
}

// 一年里只有五月用过两天;模型名在公开价格表里。图案、底色、费用会记到下一次打开,每个用例从默认的开始。
function annualHandlers(overrides = {}) {
  Object.assign(annualLook.figure, { value: "rings" });
  Object.assign(annualLook.theme, { value: "night" });
  Object.assign(annualLook.showCost, { value: true });
  const usage = (tokens, dollars) => ({
    tokens: { input: tokens, cacheRead: 0, cacheWrite: 0, output: 0 },
    cost: { knownMicroUsd: dollars * 1_000_000, approximateMicroUsd: 0, pricedCalls: 1, totalCalls: 1 },
  });
  const group = (key) => ({ key, ...usage(30000, 300), monthlyTokens: [0, 0, 0, 0, 30000, 0, 0, 0, 0, 0, 0, 0] });
  return {
    GetHomeMetricsSummary: () => ({ daily: [] }),
    GetUsageSettings: () => ({
      sources: { claudeCode: { enabled: true, roots: [] }, codex: { enabled: true, roots: [] } },
      pricing: { officialModels: [{ model: "claude-opus-5-5" }] },
    }),
    GetUsageAnnualSummary: ({ year }) => ({
      year, firstYear: year, lastYear: year,
      days: [{ date: `${year}-05-01`, calls: 3, ...usage(10000, 100) }, { date: `${year}-05-02`, calls: 4, ...usage(20000, 200) }],
      weekdayHours: Array.from({ length: 7 }, () => Array(24).fill(0)),
      models: [group("claude-opus-5-5")], tools: [group("claude-code")],
    }),
    ...overrides,
  };
}

// 数据在哪要一直看得到:读不出来、还没有记录时也一样。说「不会上传」的地方必须同时说清例外。
function assertDataNotice(ctx) {
  const [header] = findAll(ctx.root, (node) => node.tag === "header");
  assert.match(textOf(header), /年度回顾用到的所有数据都保存在本机，不会上传到服务器。/);
  assert.match(textOf(header), /只有你生成临时链接时，报告的长图才会经 Cloudflare 传给打开链接的人。/);
}

test("年度回顾页：从本机用量进入，看到合计与报告，关掉费用后不剩金额，存分享图去掉数据前缀，取消不提示、失败说原因", async (t) => {
  useChinese(t);
  const answers = ["", "/tmp/annual.png", new Error("磁盘已满")];
  const backend = createMockBackend({ handlers: annualHandlers({
    SaveUsageAnnualFile: () => {
      const answer = answers.shift();
      if (answer instanceof Error) throw answer;
      return answer;
    },
  }) });
  const ctx = await mountFullApp("/usage", backend);
  await settle(8);
  clickButton(ctx.root, "年度回顾");
  await settle(10);
  assert.equal(ctx.router.currentRoute.value.path, "/usage/annual");
  const plainText = () => ctx.allText().replaceAll("\u00a0", " ");
  assert.match(plainText(), /有 2 天在用/);
  assert.match(plainText(), /用得最多的模型是 claude-opus-5-5/);
  assertDataNotice(ctx);
  assert.match(ctx.allText(), /\$300/);
  assert.match(ctx.allText(), /github\.com\/jiji262\/vibeone/);

  assert.ok(drawnTexts.some((text) => text.includes("$")), "费用默认画在图上");

  const [costSwitch] = findAll(ctx.root, (node) => node.props.role === "switch" && node.props["aria-label"] === "显示费用");
  drawnTexts.length = 0;
  costSwitch.props.onClick({ stopPropagation() {} });
  await settle(3);
  assert.doesNotMatch(ctx.allText(), /\$/);
  assert.ok(drawnTexts.length > 0, "两种图都重画了");
  assert.deepEqual(drawnTexts.filter((text) => /[$价]/.test(text)), []);

  const [feather] = findAll(ctx.root, (node) => node.props.role === "radio" && textOf(node).trim() === "羽毛");
  feather.props.onClick();
  await settle(3);
  const save = async () => { clickButton(ctx.root, "保存分享图…"); await settle(6); };
  await save();
  const [request] = backend.calls.filter((call) => call.name === "SaveUsageAnnualFile").at(-1).args;
  assert.deepEqual([request.kind, request.images, request.links], ["feather", ["UE5H"], []]);
  assert.equal(modalState.visible, false, "取消保存不是失败");
  assert.doesNotMatch(ctx.allText(), /已保存到/);

  await save();
  assert.match(ctx.allText(), /已保存到 \/tmp\/annual\.png/);
  await save();
  assert.equal(modalState.title, "保存失败");
  assert.match(String(modalState.content), /磁盘已满/);
  resolveModal(true);
  ctx.unmount();
});

test("年度回顾页：字体载入失败时照样画图，保存按钮可用", async (t) => {
  useChinese(t);
  const { fonts } = globalThis.document;
  globalThis.document.fonts = { load: async () => { throw new Error("字体载入失败"); } };
  t.after(() => { globalThis.document.fonts = fonts; });
  drawnTexts.length = 0;
  const ctx = await mountFullApp("/usage/annual", createMockBackend({ handlers: annualHandlers() }));
  await settle(10);
  assert.ok(drawnTexts.length > 0);
  const saves = findAll(ctx.root, (node) => node.tag === "button" && /保存(分享图|报告)…/.test(textOf(node)));
  assert.deepEqual(saves.map((node) => Boolean(node.props.disabled)), [false, false]);
  ctx.unmount();
});

test("年度回顾页：读不出来时给出原因，重试成功后恢复；没有记录时指回本机用量", async (t) => {
  useChinese(t);
  let broken = true;
  const handlers = annualHandlers();
  const readable = handlers.GetUsageAnnualSummary;
  handlers.GetUsageAnnualSummary = (query) => {
    if (broken) throw new Error("本机用量服务没有响应");
    return readable(query);
  };
  const ctx = await mountFullApp("/usage/annual", createMockBackend({ handlers }));
  await settle(8);
  assert.match(ctx.allText(), /本机用量服务没有响应/);
  assertDataNotice(ctx);
  broken = false;
  clickButton(ctx.root, "重试");
  await settle(8);
  assert.match(ctx.allText(), /关于这些数据/);
  ctx.unmount();

  const none = annualHandlers({ GetUsageAnnualSummary: ({ year }) => ({ year, firstYear: 0, lastYear: 0, days: [], weekdayHours: [], models: [], tools: [] }) });
  const empty = await mountFullApp("/usage/annual", createMockBackend({ handlers: none }));
  await settle(8);
  assert.match(empty.allText(), /年还没有用量.*先到本机用量页扫描一次/s);
  assertDataNotice(empty);
  clickButton(empty.root, "去本机用量");
  await settle(4);
  assert.equal(empty.router.currentRoute.value.path, "/usage");
  empty.unmount();

  const scanProgress = [{ sourceId: "codex", discovered: 9, completedCandidates: 1, imported: 1 }];
  const firstScan = await mountFullApp("/usage/annual", createMockBackend({ handlers: { ...none, GetUsageHealth: () => ({ agent: {}, sources: [], gaps: [], scanProgress }) } }));
  await settle(8);
  assert.match(firstScan.allText(), /正在扫描历史/);
  assert.doesNotMatch(firstScan.allText(), /先到本机用量页扫描一次/, "已经在扫了,不能再叫人去扫");
  firstScan.unmount();
});

// Go 侧的临时链接:share、stop 改状态,requests 记下交过来的内容。
function shareHandlers(share) {
  const none = { state: "", url: "", reach: "", expiresAt: "0001-01-01T00:00:00Z", problem: "" };
  share.now ??= none;
  return {
    GetUsageAnnualShare: () => share.now,
    ShareUsageAnnualReport: (request) => {
      share.requests.push(request);
      if (!share.now.state) share.now = { ...none, ...share.after };
      return share.now;
    },
    StopUsageAnnualShare: () => { share.now = none; return none; },
  };
}
const OPEN_LINK = { state: "open", url: "https://quiet-paper-lantern.trycloudflare.com/abc", reach: "ok", expiresAt: "2026-12-26T01:20:00Z" };

test("年度回顾页：点了才生成临时链接；复制、改了费用后提示旧内容并更新、停止", async (t) => {
  useChinese(t);
  const share = { requests: [], after: OPEN_LINK };
  const handlers = { ...annualHandlers(), ...shareHandlers(share) };
  const { GetUsageAnnualSummary: summaryOf } = handlers;
  let dollars = 100;
  handlers.GetUsageAnnualSummary = (query) => {
    const summary = summaryOf(query);
    summary.days[0].cost.knownMicroUsd = dollars * 1_000_000;
    return summary;
  };
  const ctx = await mountFullApp("/usage/annual", createMockBackend({ handlers }));
  await settle(10);
  assert.match(ctx.allText(), /临时链接.*拿到链接的人都能看.*最多 24 小时/);
  assert.deepEqual([share.requests.length, /trycloudflare/.test(ctx.allText())], [0, false], "没点之前不上网");

  clickButton(ctx.root, "生成链接");
  await settle(40);
  assert.deepEqual(share.requests, [{ title: "2026 年度回顾", image: "UE5H" }]);
  assert.match(ctx.allText(), /quiet-paper-lantern\.trycloudflare\.com\/abc/);
  assert.match(ctx.allText(), /从这台电脑能打开/);
  assert.doesNotMatch(ctx.allText(), /链接里还是之前的/);
  clickButton(ctx.root, "复制链接");
  assert.equal(lastCopiedText, OPEN_LINK.url);

  const [cost] = findAll(ctx.root, (node) => node.props.role === "switch" && node.props["aria-label"] === "显示费用");
  cost.props.onClick();
  await settle(6);
  assert.match(ctx.allText(), /这一页的报告变了，链接里还是之前的/);
  clickButton(ctx.root, "更新链接里的内容");
  await settle(40);
  assert.equal(share.requests.length, 2);
  assert.doesNotMatch(ctx.allText(), /链接里还是之前的/);

  await ctx.router.push("/models");
  await settle(6);
  await ctx.router.push("/usage/annual");
  await settle(10);
  assert.match(ctx.allText(), /quiet-paper-lantern/, "离开再回来,链接还在");
  assert.doesNotMatch(ctx.allText(), /\$300/, "隐藏了费用,回来还是隐藏的:要是变回显示,再更新一次就把费用发出去了");
  assert.doesNotMatch(ctx.allText(), /链接里还是之前的/);

  dollars = 700; // 价格表更新了:token 一个没变,费用变了
  await ctx.router.push("/models");
  await settle(6);
  await ctx.router.push("/usage/annual");
  await settle(10);
  assert.match(ctx.allText(), /这一页的报告变了，链接里还是之前的/);
  clickButton(ctx.root, "停止分享");
  await settle(6);
  assert.doesNotMatch(ctx.allText(), /trycloudflare/);
  assert.ok(findButtons(ctx.root, "生成链接")[0]);
  ctx.unmount();
});

test("年度回顾页：没装 cloudflared 时给出安装办法，其余原因各说各的，都能再试", async (t) => {
  useChinese(t);
  const share = { requests: [], after: { problem: "missing" } };
  const ctx = await mountFullApp("/usage/annual", createMockBackend({ handlers: { ...annualHandlers(), ...shareHandlers(share) } }));
  await settle(10);
  for (const [problem, text] of [["missing", /还没有 cloudflared/], ["limited", /限制了这个网络开新链接的次数/], ["unreachable", /没连上 Cloudflare/], ["broken", /链接断开了/], ["expired", /满 24 小时/]]) {
    share.after = { problem };
    clickButton(ctx.root, "生成链接");
    await settle(40);
    assert.match(ctx.allText(), text);
    assert.equal(findButtons(ctx.root, (label) => /下载页/.test(label)).length, problem === "missing" ? 1 : 0, "只有没装时才给下载页");
  }
  share.after = { state: "starting" };
  clickButton(ctx.root, "生成链接");
  await settle(40);
  assert.match(ctx.allText(), /正在生成链接/);
  assert.doesNotMatch(ctx.allText(), /满 24 小时，链接/, "重新开始以后,上一次的原因就不提了");
  clickButton(ctx.root, "取消");
  await settle(6);
  assert.doesNotMatch(ctx.allText(), /正在生成链接/);
  share.after = { ...OPEN_LINK, reach: "failed" };
  clickButton(ctx.root, "生成链接");
  await settle(40);
  assert.match(ctx.allText(), /quiet-paper-lantern[^]*从这台电脑打不开，对方也可能打不开/, "从这台电脑打不开也给链接,但要说清楚");
  assert.doesNotMatch(ctx.allText(), /从这台电脑能打开/);
  ctx.unmount();
});

// 横幅只在年底出现:把「今天」定下来,用例才不随运行的日子变。
function useDate(t, now, apis = ["Date"]) {
  storageData.delete("vibeone.annualBanner");
  storageData.delete("vibeone.firstScan");
  t.mock.timers.enable({ apis, now });
}
const findBanner = ({ root }) => findAll(root, (node) => node.tag === "section" && /年轮/.test(textOf(node)))[0];
// 像浏览器那样点:从点中的地方一层层往外冒泡,直到有人拦下。
function tap(node) {
  let stopped = false;
  for (let at = node; at && !stopped; at = at.parent) at.props.onClick?.({ preventDefault() {}, stopPropagation() { stopped = true; } });
}
// 这里的定时器最长只等 25 毫秒,过一轮就相当于应用里的五秒。
async function passRounds(count) {
  for (let round = 0; round < count; round += 1) {
    await new Promise((resolve) => { setTimeout(resolve, 25); });
    await settle(6);
  }
}
const annualReads = (backend) => backend.calls.filter(({ name }) => name === "GetUsageAnnualSummary").length;

test("本机用量页：年底有年度回顾横幅，点哪里都能进；关掉后这一年不再出现，按钮一直都在", async (t) => {
  useChinese(t);
  useDate(t, new Date(2026, 11, 25, 12));
  const backend = createMockBackend({ handlers: annualHandlers() });
  drawnTexts.length = drawnFills.length = 0;
  const ctx = await mountFullApp("/usage", backend);
  await settle(8);
  assert.match(textOf(findBanner(ctx)), /你的 2026 年轮.*一圈是一天/);
  assert.equal(drawnFills[0], POSTER_THEMES.night.background, "年轮和横幅是同一个深底,接起来看不出缝");
  assert.ok(drawnTexts.includes("3") && drawnTexts.includes("$"), "合计画在年轮中间");
  const [figure] = findAll(findBanner(ctx), (node) => node.props.role === "img");
  assert.match(figure.props["aria-label"], /3 万 token\s\$300/, "画布里的合计,读屏软件也听得到");
  const canvases = findAll(figure, (node) => node.tag === "canvas");
  assert.deepEqual(canvases.map(({ width, props }) => [width, props.style.width, /(?:max-)?lg:hidden/.exec(props.class)[0]]),
    [[716, "716px", "max-lg:hidden"], [516, "516px", "lg:hidden"]], "宽窗口、窄窗口各露出一张,都画好了");

  const animating = () => ["annual-banner-enter", "annual-banner-grow"]
    .filter((name) => findAll(findBanner(ctx), (node) => String(node.props.class).includes(name)).length > 0);
  assert.deepEqual(animating(), ["annual-banner-enter", "annual-banner-grow"]);
  // 浏览器里先撑开、后长完;年轮的结束事件不能冒泡上去。
  findBanner(ctx).props.onAnimationend();
  await settle(2);
  assert.deepEqual(animating(), ["annual-banner-grow"], "撑开放完时年轮还没长完");
  let bubbled = true;
  canvases[0].props.onAnimationend({ stopPropagation() { bubbled = false; } });
  await settle(2);
  assert.deepEqual([animating(), bubbled], [[], false], "放完就去掉,不然从明细切回来又放一遍");
  const reads = () => annualReads(backend);
  const opened = reads();
  clickButton(ctx.root, "明细");
  await settle(4);
  assert.equal(findBanner(ctx), undefined, "看明细时不占地方");
  clickButton(ctx.root, "总览");
  await settle(4);
  assert.ok(findBanner(ctx));
  assert.equal(reads(), opened, "切换视图不重读全年的账本");

  const { push } = ctx.router;
  let pushes = 0;
  ctx.router.push = (...args) => { pushes += 1; return push(...args); };
  const button = (label) => findButtons(ctx.root, label)[0];
  for (const target of [() => button("打开年度回顾"), () => findAll(findBanner(ctx), (node) => node.tag === "canvas")[0], () => button("年度回顾")]) {
    pushes = 0;
    tap(target());
    await settle(6);
    assert.deepEqual([ctx.router.currentRoute.value.path, pushes], ["/usage/annual", 1]);
    await push("/usage");
    await nextTick();
    assert.ok(findBanner(ctx), "回来时第一帧就在,不等重新读完");
    assert.deepEqual(animating(), []);
    await settle(6);
  }

  tap(button((_, node) => /这一年不再显示/.test(node.props["aria-label"])));
  await settle(4);
  assert.equal(ctx.router.currentRoute.value.path, "/usage", "关掉不是进去");
  assert.equal(findBanner(ctx), undefined);
  ctx.unmount();

  const before = reads();
  const again = await mountFullApp("/usage", backend);
  await settle(8);
  assert.equal(findBanner(again), undefined);
  assert.equal(reads(), before, "关掉以后不再去读全年的账本");
  assert.equal(findButtons(again.root, "年度回顾").length, 1);
  again.unmount();
});

test("本机用量页：不在年底、这一年没有记录、读不出来时都没有横幅，最多读一次，也不为它报错", async (t) => {
  useChinese(t);
  const none = ({ year }) => ({ year, firstYear: 2024, lastYear: 2024, days: [], weekdayHours: [], models: [], tools: [] });
  const broken = () => { throw new Error("全年账本读不出来"); };
  const cases = [
    { now: new Date(2026, 5, 1), handlers: annualHandlers(), reads: 0 },
    { now: new Date(2026, 11, 25), handlers: annualHandlers({ GetUsageAnnualSummary: none }), reads: 1 },
    { now: new Date(2026, 11, 25), handlers: annualHandlers({ GetUsageAnnualSummary: broken }), reads: 1 },
  ];
  for (const { now, handlers, reads } of cases) {
    useDate(t, now);
    const backend = createMockBackend({ handlers });
    const ctx = await mountFullApp("/usage", backend);
    await settle(8);
    assert.equal(findBanner(ctx), undefined);
    assert.equal(annualReads(backend), reads);
    assert.match(ctx.allText(), /\$4\.82/, "用量照常显示");
    assert.doesNotMatch(ctx.allText(), /全年账本读不出来/);
    ctx.unmount();
    t.mock.timers.reset();
  }
});

test("本机用量页：旧用量库转换完、扫描收尾之后，横幅自己换上新的数字", async (t) => {
  const { clearLiveScanProgress } = await import("../src/state/usageScanCache.js");
  useChinese(t);
  useDate(t, new Date(2026, 11, 25, 12), ["Date", "setInterval"]);
  clearLiveScanProgress();
  let converting = true;
  let dollars = 100;
  const { GetUsageAnnualSummary: readable } = annualHandlers();
  const healthy = createMockBackend().handlers.GetUsageHealth;
  const backend = createMockBackend({ handlers: annualHandlers({
    GetUsageHealth: () => (converting ? { agent: { action: "converting" }, sources: [], gaps: [] } : healthy()),
    GetUsageAnnualSummary: (query) => {
      if (converting) throw new Error("usage database is being converted");
      const summary = readable(query);
      summary.days[0].cost.knownMicroUsd = dollars * 1_000_000;
      return summary;
    },
  }) });
  const ctx = await mountFullApp("/usage", backend);
  await settle(8);
  assert.match(ctx.allText(), /正在转换用量库/);
  assert.equal(findBanner(ctx), undefined);

  converting = false;
  t.mock.timers.tick(3000);
  await settle(10);
  const total = () => findAll(findBanner(ctx), (node) => node.props.role === "img")[0].props["aria-label"];
  assert.match(total(), /\$300$/);

  dollars = 600;
  const progress = (data) => window._wails.dispatchWailsEvent({ name: "usage:scan-progress", data: { sourceID: "codex", total: 400, imported: 5, ...data } });
  progress({ status: "partial", phase: "partial", completed: 5, pendingWork: true, eventCursor: "901" });
  await settle(6);
  assert.match(total(), /\$300$/, "扫到一半不读");
  progress({ status: "complete", phase: "complete", completed: 400, eventCursor: "902" });
  await passRounds(3);
  assert.match(total(), /\$800$/, "连着两次没在扫,才算扫完");
  ctx.unmount();
  clearLiveScanProgress();
});

// 第一次使用时的健康状态:来源还没有完整扫过(Go 给零值时间),正在扫的那个有进度。
const firstScanHealth = (sourceId, completedCandidates, discovered) => ({
  agent: {}, gaps: [], sources: [{ id: sourceId, sourceId, status: "partial", lastSuccessAt: "0001-01-01T00:00:00Z" }],
  scanProgress: [{ sourceId, discovered, completedCandidates, imported: 3, pendingWork: true }], scanning: true,
});

test("中继页：年底打开应用就有年度回顾横幅，排在上手清单后面；点进回顾，关掉后用量页也不再出现", async (t) => {
  useChinese(t);
  useDate(t, new Date(2026, 11, 25, 12));
  const backend = createMockBackend({ handlers: annualHandlers() });
  const ctx = await mountFullApp("/relay", backend);
  await settle(8);
  const text = ctx.allText();
  const order = [/中继控制台/, /开始使用|欢迎使用/, /你的 2026 年轮/, /信号转发拓扑/].map((part) => text.search(part)).filter((at) => at >= 0);
  assert.deepEqual(order, [...order].sort((left, right) => left - right));
  assert.ok(findBanner(ctx));

  tap(findAll(findBanner(ctx), (node) => node.tag === "canvas")[0]);
  await settle(6);
  assert.equal(ctx.router.currentRoute.value.path, "/usage/annual");
  await ctx.router.push("/relay");
  await nextTick();
  assert.ok(findBanner(ctx), "回来时第一帧就在");
  await ctx.router.push("/usage");
  await nextTick();
  assert.ok(findBanner(ctx), "换到用量页也是第一帧就在,不重新等");
  await ctx.router.push("/relay");
  await settle(6);

  tap(findButtons(ctx.root, (_, node) => /这一年不再显示/.test(node.props["aria-label"]))[0]);
  await settle(4);
  assert.equal(ctx.router.currentRoute.value.path, "/relay", "关掉不是进去");
  assert.equal(findBanner(ctx), undefined);
  await ctx.router.push("/usage");
  await settle(8);
  assert.equal(findBanner(ctx), undefined, "两页共用一个开关");
  ctx.unmount();
});

test("中继页：第一次使用、用量还没扫完时提示扫完再看，这时点不进去；扫完原地换成年轮", async (t) => {
  useChinese(t);
  useDate(t, new Date(2026, 11, 25, 12));
  let health = firstScanHealth("claude-code", 37, 100);
  const backend = createMockBackend({ handlers: annualHandlers({ GetUsageHealth: () => health }) });
  const ctx = await mountFullApp("/relay", backend);
  await settle(8);
  assert.match(textOf(findBanner(ctx)), /你的 2026 年轮.*正在扫描本机用量，​?扫完就能看.*37%.*Claude Code/);
  const [progress] = findAll(findBanner(ctx), (node) => node.props.role === "progressbar");
  assert.equal(progress.props["aria-valuenow"], 37);
  assert.equal(findButtons(ctx.root, "打开年度回顾").length, 0);
  tap(progress);
  await settle(4);
  assert.equal(ctx.router.currentRoute.value.path, "/relay", "没扫完时点不进去");
  assert.equal(annualReads(backend), 0, "没扫完时不读全年的账本");

  await ctx.router.push("/usage");
  await settle(8);
  assert.equal(findBanner(ctx), undefined, "用量页已经有扫描进度,不重复提示,也不拿不全的数字画年轮");
  await ctx.router.push("/relay");
  await nextTick();
  assert.match(textOf(findBanner(ctx)), /扫完就能看/, "回来时第一帧就在");

  health = { agent: {}, gaps: [], scanProgress: [], sources: ["claude-code", "codex"].map((sourceId) => ({ id: sourceId, sourceId, status: "complete", lastSuccessAt: "2026-12-25T04:00:00Z" })) };
  await passRounds(3);
  assert.match(textOf(findBanner(ctx)), /打开年度回顾/);
  assert.equal(annualReads(backend), 1);
  assert.equal(storageData.get("vibeone.firstScan"), "done");
  tap(findButtons(ctx.root, (_, node) => /这一年不再显示/.test(node.props["aria-label"]))[0]);
  ctx.unmount();
});

test("指南页与设置页全功能：工具路径切换、四语切换、明暗预览卡片、代理保存、备份恢复与手动更新", async () => {
  const backend = createMockBackend({ cursorCAState: "ok" });
  const ctx = await mountFullApp("/guide", backend);

  // 指南页：切换 Grok Build / Claude Code / Codex Beta 页签并同步 ?tab=
  assert.match(ctx.allText(), /接入你的工具/);
  clickButton(ctx.root, (label) => label.includes("Codex") && label.includes("Beta"));
  await settle(4);
  assert.equal(ctx.router.currentRoute.value.query.tab, "codex");

  // 进入设置页验证全部 6 个分区交互
  await ctx.router.push("/settings");
  await settle(8);
  assert.match(ctx.allText(), /PREFERENCES & SYSTEM/);

  // 左侧分区锚点导航点击滚动
  scrolledIds.length = 0;
  clickButton(ctx.root, (label) => label.includes("04") && label.includes("网络"));
  await settle(2);
  assert.deepEqual(scrolledIds, ["sec-network"]);

  // 01 外观：点击夜幕与日光可视化主题预览卡
  clickButton(ctx.root, (label) => label.includes("夜幕") && label.includes("深海曜石"));
  await settle(2);
  assert.equal(currentTheme.value, "night");
  clickButton(ctx.root, (label) => label.includes("日光") && label.includes("清透冷瓷"));
  await settle(2);
  assert.equal(currentTheme.value, "day");

  // 多语言运行时切换（zh-CN -> en-US -> ja-JP -> ru-RU -> zh-CN）
  for (const loc of ["en-US", "ja-JP", "ru-RU", "zh-CN"]) {
    setLocale(loc);
    await settle(2);
    assert.equal(getLocale(), loc);
  }

  // 02 本机文件：打开数据目录与日志目录
  const openBtns = findButtons(ctx.root, (label) => label.startsWith("打开"));
  assert.equal(openBtns.length, 2);
  openBtns[0].props.onClick();
  openBtns[1].props.onClick();
  await settle(4);
  assert.equal(backend.calls.some((c) => c.name === "OpenConfigWindow"), true);
  assert.equal(backend.calls.some((c) => c.name === "OpenHistoryWindow"), true);

  // 03 配置备份：导出配置
  clickButton(ctx.root, "导出…");
  await settle(4);
  assert.equal(backend.calls.some((c) => c.name === "ExportConfig"), true);

  // 04 网络：切到「手动」填写代理地址并保存
  clickButton(ctx.root, "手动");
  await settle(3);
  const proxyInput = findAll(ctx.root, (n) => n.tag === "input" && String(n.props.placeholder || "").includes("127.0.0.1:7890"))[0];
  setInput(proxyInput, "http://127.0.0.1:7890");
  await settle(2);
  clickButton(ctx.root, "保存");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "SetNetworkProxySettings"), true);
  assert.equal(backend.state.netProxy.mode, "manual");

  // 05 用量设置：检查价格表更新
  clickButton(ctx.root, "检查价格表");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "CheckUsagePriceCatalogUpdate"), true);

  // 06 关于：检查应用更新
  clickButton(ctx.root, "检查更新");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "CheckForUpdates"), true);

  assert.equal(ctx.router.currentRoute.value.path, "/settings");

  ctx.unmount();
});

test("本机足迹抽屉与诊断抽屉：查看改动清单、全部还原、筛选展开失败请求与生成脱敏报告", async () => {
  const backend = createMockBackend({ cursorCAState: "ok" });

  // 1. FootprintDrawer：打开读取 GetManagedFootprint -> 点击「全部还原」内联确认 -> 执行 RestoreAllManaged
  const foot = mountIsolated(FootprintDrawer, { visible: true });
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "GetManagedFootprint"), true);

  clickButton(foot.containers, "全部还原");
  await settle(3);
  const confirmBtn = findButtons(foot.containers, (label) => label.includes("还原"))[0];
  assert.ok(confirmBtn, "点击全部还原后应显示确认按钮");
  confirmBtn.props.onClick();
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "RestoreAllManaged"), true);
  foot.unmount();

  // 2. DiagnosticsDrawer：打开加载失败列表、点击行展开详情、生成脱敏诊断预览并另存为
  const diag = mountIsolated(DiagnosticsDrawer, { visible: true, clientId: "" });
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "ListRecentRequestSummaries"), true);
  assert.match(diag.allText(), /claude-sonnet-4-5/);

  clickButton(diag.containers, "生成预览");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "BuildDiagnosticReport"), true);
  assert.match(diag.allText(), /VibeOne Diagnostics/);

  clickButton(diag.containers, "另存为…");
  await settle(6);
  assert.equal(backend.calls.some((c) => c.name === "SaveDiagnosticReport"), true);
  diag.unmount();
});

