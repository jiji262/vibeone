import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子要先于 appState 的解析注册，所以业务模块用动态 import。
const {
  buildModelAdapterTestRequestHash,
  createEmptyProvider,
  createEmptyProviderModel,
  flattenProvidersToModelAdapters,
  normalizeModelAdapterTestResult,
  normalizeProvider,
  OPENAI_ENDPOINT_CHAT_COMPLETIONS,
  OPENAI_ENDPOINT_CUSTOM,
  OPENAI_ENDPOINT_RESPONSES,
} = await import("../src/state/appState.js");
const { canFallbackToChat, switchModelToChat, withChatEndpoint } = await import("../src/state/endpointFallback.js");

// C18 阶段一：测速 404/405 时由用户点击把单个模型改用 /v1/chat/completions 再测一次。
const LEGAL_ENDPOINTS = new Set([OPENAI_ENDPOINT_RESPONSES, OPENAI_ENDPOINT_CHAT_COMPLETIONS, OPENAI_ENDPOINT_CUSTOM]);

function makeProvider(overrides = {}) {
  return normalizeProvider({
    ...createEmptyProvider(),
    id: "p1",
    displayName: "Relay",
    type: "openai",
    baseURL: "https://api.example.test/v1",
    apiKey: "sk-test",
    models: [
      { ...createEmptyProviderModel("m1", "m1"), id: "model-1" },
      { ...createEmptyProviderModel("m2", "m2"), id: "model-2", reasoningEffort: "high" },
    ],
    ...overrides,
  });
}

function adapterOf(provider, modelID) {
  return flattenProvidersToModelAdapters([provider]).find((adapter) => adapter.modelID === modelID);
}

function failed(httpStatus) {
  return { status: "error", httpStatus };
}

test("只有 OpenAI 兼容、responses 端点、上游 404/405 且不是本机 Codex 账号时才提供改用", () => {
  const adapter = adapterOf(makeProvider(), "m1");
  assert.equal(canFallbackToChat(adapter, failed(404)), true);
  assert.equal(canFallbackToChat(adapter, failed(405)), true);
  for (const status of [0, 400, 401, 403, 422, 429, 500, 502]) {
    assert.equal(canFallbackToChat(adapter, failed(status)), false, `HTTP ${status} 不该提供改用`);
  }
  assert.equal(canFallbackToChat(adapter, { status: "success", httpStatus: 404 }), false);
  assert.equal(canFallbackToChat(adapter, null), false);
  assert.equal(canFallbackToChat({ ...adapter, openAIEndpoint: OPENAI_ENDPOINT_CHAT_COMPLETIONS }, failed(404)), false);
  assert.equal(canFallbackToChat({ ...adapter, openAIEndpoint: OPENAI_ENDPOINT_CUSTOM }, failed(404)), false);
  assert.equal(canFallbackToChat({ ...adapter, credentialSource: "local-codex" }, failed(404)), false);
  assert.equal(canFallbackToChat({ ...adapter, type: "anthropic" }, failed(404)), false);
});

test("Base URL 已经写死端点时改端点不会换地址，不提供改用", () => {
  const adapter = adapterOf(makeProvider(), "m1");
  for (const baseURL of ["https://x.test/v1/responses", "https://x.test/v1/Responses/", "https://x.test/v1/chat/completions"]) {
    assert.equal(canFallbackToChat({ ...adapter, baseURL }, failed(404)), false, baseURL);
  }
});

test("改用只换这一个模型的端点，其余字段与原渠道一致，原对象不被修改", () => {
  const provider = makeProvider();
  const before = JSON.stringify(provider);
  const next = withChatEndpoint(provider, "m2");
  assert.equal(JSON.stringify(provider), before, "不能就地修改 appState 里的渠道");
  assert.deepEqual(next.models.map((model) => model.openAIEndpoint), [OPENAI_ENDPOINT_RESPONSES, OPENAI_ENDPOINT_CHAT_COMPLETIONS]);
  const expected = normalizeProvider(provider);
  expected.models[1].openAIEndpoint = OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  assert.deepEqual(next, expected);
  assert.equal(withChatEndpoint(provider, "missing"), null);
});

test("改用后写进配置的端点仍是三个合法值之一，没有新枚举", () => {
  const next = withChatEndpoint(makeProvider(), "m1");
  const endpoints = [
    ...normalizeProvider(next).models.map((model) => model.openAIEndpoint),
    ...flattenProvidersToModelAdapters([next]).map((adapter) => adapter.openAIEndpoint),
  ];
  for (const endpoint of endpoints) assert.ok(LEGAL_ENDPOINTS.has(endpoint), endpoint);
});

test("点击后按下标保存改过端点的渠道，再用新端点重测同一个模型", async () => {
  const provider = makeProvider();
  const calls = [];
  const deps = {
    providers: [makeProvider({ id: "p0" }), provider],
    save: async (index, draft) => {
      calls.push(["save", index, draft.models.map((model) => model.openAIEndpoint)]);
      return { ok: true, index, provider: draft };
    },
    retest: async (adapter) => { calls.push(["retest", adapter.modelID, adapter.openAIEndpoint]); },
  };
  const oldAdapter = adapterOf(provider, "m1");
  const result = await switchModelToChat(provider, oldAdapter, deps);
  assert.deepEqual(result, { ok: true });
  assert.deepEqual(calls, [
    ["save", 1, [OPENAI_ENDPOINT_CHAT_COMPLETIONS, OPENAI_ENDPOINT_RESPONSES]],
    ["retest", "m1", OPENAI_ENDPOINT_CHAT_COMPLETIONS],
  ]);
  assert.notEqual(
    buildModelAdapterTestRequestHash(adapterOf(withChatEndpoint(provider, "m1"), "m1")),
    buildModelAdapterTestRequestHash(oldAdapter),
    "新端点的测速结果不能沿用旧结果",
  );
});

test("保存失败时原样返回错误且不重测；渠道已不在列表里时什么都不做", async () => {
  const provider = makeProvider();
  let retested = 0;
  const retest = async () => { retested += 1; };
  const saveFailed = await switchModelToChat(provider, adapterOf(provider, "m1"), {
    providers: [provider], save: async () => ({ ok: false, error: "写盘失败" }), retest,
  });
  assert.deepEqual(saveFailed, { ok: false, error: "写盘失败" });

  let saved = 0;
  const missing = await switchModelToChat(provider, adapterOf(provider, "m1"), {
    providers: [], save: async () => { saved += 1; return { ok: true }; }, retest,
  });
  assert.equal(missing.ok, false);
  assert.ok(missing.error);
  assert.equal(saved, 0);
  assert.equal(retested, 0);
});

test("测速结果收下 httpStatus；后端没给时为 0，其余字段与改动前一致", () => {
  const raw = { adapterID: "a", requestHash: "h", status: "error", error: "测试失败 · HTTP 404", rawResponse: "x", testedAt: "t" };
  const { httpStatus, ...legacy } = normalizeModelAdapterTestResult(raw);
  assert.equal(httpStatus, 0);
  assert.deepEqual(legacy, {
    adapterID: "a", requestHash: "h", status: "error", tokensPerSecond: 0, firstTextTokenMS: 0, totalDurationMS: 0,
    outputTokens: 0, tokensEstimated: false, summaryText: "测试失败 · HTTP 404", error: "测试失败 · HTTP 404",
    rawResponse: "x", testedAt: "t",
  });
  assert.equal(normalizeModelAdapterTestResult({ ...raw, httpStatus: 404 }).httpStatus, 404);
  assert.equal(normalizeModelAdapterTestResult({ ...raw, httpStatus: "abc" }).httpStatus, 0);
  assert.equal(normalizeModelAdapterTestResult({ ...raw, httpStatus: -1 }).httpStatus, 0);
});

test("保存抛错时转成失败结果，不重测", async () => {
  const provider = makeProvider();
  let retested = 0;
  const result = await switchModelToChat(provider, adapterOf(provider, "m1"), {
    providers: [provider],
    save: async () => { throw new Error("backend unavailable"); },
    retest: async () => { retested += 1; },
  });
  assert.equal(result.ok, false);
  assert.match(String(result.error), /backend unavailable/);
  assert.equal(retested, 0);
});
