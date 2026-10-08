import {
  flattenProvidersToModelAdapters,
  normalizeProvider,
  OPENAI_ENDPOINT_CHAT_COMPLETIONS,
  OPENAI_ENDPOINT_RESPONSES,
  toUserError,
} from "@/state/appState";

// 测速失败后的端点降级（C18 阶段一）：只在用户点击时把单个模型改用 /v1/chat/completions 并重测。
// 不自动探测、不新增端点枚举，写进配置的仍是三个合法值之一。

// 上游没有 responses 路由时常见的两个状态码；401/403/429/5xx 与端点形态无关。
const MISSING_ROUTE_STATUSES = new Set([404, 405]);

// Base URL 已写死端点时请求地址不随模型端点变化（与 Go OpenAIEndpointFromBaseURL 同口径）。
const ENDPOINT_IN_BASE_URL = /\/(?:responses|chat\/completions)\/*$/i;

export function canFallbackToChat(adapter, result) {
  if (!adapter || result?.status !== "error" || !MISSING_ROUTE_STATUSES.has(result.httpStatus)) {
    return false;
  }
  return adapter.type === "openai"
    && adapter.credentialSource !== "local-codex"
    && adapter.openAIEndpoint === OPENAI_ENDPOINT_RESPONSES
    && !ENDPOINT_IN_BASE_URL.test(String(adapter.baseURL || "").trim());
}

// withChatEndpoint 返回渠道的副本，只把 modelID 对应模型的端点换成 chat；找不到模型返回 null。
export function withChatEndpoint(provider, modelID) {
  const next = normalizeProvider(provider);
  const model = next.models.find((item) => item.modelID === modelID);
  if (!model) return null;
  model.openAIEndpoint = OPENAI_ENDPOINT_CHAT_COMPLETIONS;
  return next;
}

// switchModelToChat 保存改过端点的渠道，再用保存后的模型配置重测。
// deps: { providers, save(index, provider), retest(adapter) }，由调用方传入 appState 与 saveProviderAt。
export async function switchModelToChat(provider, adapter, { providers, save, retest }) {
  const index = providers.indexOf(provider);
  const next = index >= 0 ? withChatEndpoint(provider, adapter.modelID) : null;
  if (!next) return { ok: false, error: "渠道或模型已不在列表里，请刷新后重试" };
  const saved = await save(index, next).catch((error) => ({ ok: false, error: toUserError(error) }));
  if (!saved.ok) return { ok: false, error: saved.error };
  const retestAdapter = flattenProvidersToModelAdapters([saved.provider || next])
    .find((item) => item.modelID === adapter.modelID);
  if (retestAdapter) await retest(retestAdapter);
  return { ok: true };
}
