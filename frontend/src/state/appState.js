import { computed, reactive, watchSyncEffect } from "vue";
import { Events } from "@wailsio/runtime";
import dayjs from "dayjs";
import {
  activateLicense as activateLicenseApi,
  checkForUpdates,
  deactivateLicense as deactivateLicenseApi,
  discoverProviderModels as discoverProviderModelsRequest,
  getAppVersion,
  getCursorCAStatus as getCursorCAStatusApi,
  getHomeMetricsSummary,
  getLicenseStatus as getLicenseStatusApi,
  getModelAdapterTestResults,
  installReadyUpdate,
  getProxyState,
  openConfigWindow as openConfig,
  loadUserConfig,
  openLicenseRenewalPage as openLicenseRenewalPageApi,
  openLogsDirectory,
  refreshLicense as refreshLicenseApi,
  releaseLicenseDevice as releaseLicenseDeviceApi,
  openModelConfig,
  openModelEditor,
  saveUserConfig,
  startProxyService,
  stopProxyService,
  testModelAdapter,
} from "@/services/clientApi";
import {
  CLIENT_IDS,
  normalizeClientBinding,
  normalizeClients,
  validateClients,
} from "@/state/clientBindings";
import { configHealthFromState, configRecovered, createRecoveryReload } from "@/state/configHealth";
import { buildCloneName } from "@/state/providerDraft";
import { describeUpdateError } from "@/state/updateErrors";

const APP_STATE_STORAGE_KEY = "cursor-client:runtime-state:v2";
const GENERIC_SERVICE_ERROR = "服务错误";
const SUPPORTED_MODEL_ADAPTER_TYPES = new Set(["openai", "anthropic"]);
const SUPPORTED_REASONING_EFFORTS = new Set(["low", "medium", "high", "xhigh", "max"]);
const SUPPORTED_ANTHROPIC_THINKING_EFFORTS = new Set(["low", "medium", "high", "xhigh", "max"]);
export const ANTHROPIC_THINKING_EFFORT_DEFAULT = "xhigh";
export const OPENAI_ENDPOINT_RESPONSES = "/v1/responses";
export const OPENAI_ENDPOINT_CHAT_COMPLETIONS = "/v1/chat/completions";
export const OPENAI_ENDPOINT_CUSTOM = "/custom";
export const PROMPT_CACHE_MODE_AUTO = "auto";
export const PROMPT_CACHE_MODE_OFF = "off";
export const PROMPT_CACHE_MODE_IMPLICIT = "implicit";
export const PROMPT_CACHE_MODE_HYBRID = "hybrid";
export const ANTHROPIC_IMAGE_PLACEMENT_AUTO = "auto";
export const ANTHROPIC_IMAGE_PLACEMENT_PRESERVE = "preserve";
export const ANTHROPIC_IMAGE_PLACEMENT_RELOCATE = "relocate-last-user";
export const OPENAI_EXTRA_PARAMS_DEFAULT_JSON = `{
  "service_tier": "priority"
}`;
export const EXTRA_PARAMS_DEFAULT_JSON = `{
}`;
export const CUSTOM_HEADERS_DEFAULT_JSON = `{
}`;
const SUPPORTED_OPENAI_ENDPOINTS = new Set([OPENAI_ENDPOINT_RESPONSES, OPENAI_ENDPOINT_CHAT_COMPLETIONS, OPENAI_ENDPOINT_CUSTOM]);
const SUPPORTED_PROMPT_CACHE_MODES = new Set([PROMPT_CACHE_MODE_AUTO, PROMPT_CACHE_MODE_OFF, PROMPT_CACHE_MODE_IMPLICIT, PROMPT_CACHE_MODE_HYBRID]);
const SUPPORTED_ANTHROPIC_IMAGE_PLACEMENTS = new Set([ANTHROPIC_IMAGE_PLACEMENT_AUTO, ANTHROPIC_IMAGE_PLACEMENT_PRESERVE, ANTHROPIC_IMAGE_PLACEMENT_RELOCATE]);
const SUPPORTED_ROUTE_MODES = new Set(["local", "upstream"]);
const PROXY_STATE_EVENT = "proxy:state";
const USER_CONFIG_CHANGED_EVENT = "user-config:changed";
const UPDATE_STATE_EVENT = "update:state";
const UPDATE_PROGRESS_EVENT = "update:progress";
const UPDATE_READY_EVENT = "update:ready";
const UPDATE_ERROR_EVENT = "update:error";
const MODEL_ADAPTER_TEST_UPDATED_EVENT = "model-adapter-test:updated";
const SUPPORTED_MODEL_ADAPTER_TEST_STATUSES = new Set(["idle", "running", "success", "error"]);
const HOME_METRICS_MIN_LOADING_MS = 600;

export const ROUTE_MODE_OPTIONS = [
  { label: "本地服务模式", value: "local" },
  { label: "直连 Cursor 模式", value: "upstream" },
];

function asString(value) {
  if (typeof value === "string") {
    return value.trim();
  }
  if (value instanceof String) {
    return value.toString().trim();
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return "";
}

function asBoolean(value, fallback = false) {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "number") {
    return value !== 0;
  }
  const normalized = asString(value).toLowerCase();
  if (!normalized) {
    return fallback;
  }
  return normalized === "true" || normalized === "1" || normalized === "yes";
}

function asArray(value) {
  return Array.isArray(value) ? value : [];
}

function asPositiveIntegerString(value) {
  const text = asString(value);
  if (!text) {
    return "";
  }
  if (!/^\d+$/.test(text)) {
    return "";
  }
  return Number(text) > 0 ? text : "";
}

function asPositiveInteger(value) {
  const text = asPositiveIntegerString(value);
  if (!text) {
    return 0;
  }
  return Number(text);
}

function asNumber(value, fallback = 0) {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  const text = asString(value);
  if (!text) {
    return fallback;
  }
  const parsed = Number(text);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function formatReleaseDate(value) {
  const text = asString(value);
  if (!text) {
    return "未知";
  }
  const parsed = dayjs(text);
  if (!parsed.isValid()) {
    return text;
  }
  return parsed.format("YYYY-MM-DD HH:mm");
}

function normalizeRouteMode(value, fallback = "local") {
  const text = asString(value).toLowerCase();
  if (SUPPORTED_ROUTE_MODES.has(text)) {
    return text;
  }
  return fallback;
}

function normalizeBaseURL(value) {
  const text = asString(value);
  if (!text) {
    return "";
  }
  try {
    const parsed = new URL(text);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return "";
    }
    parsed.protocol = parsed.protocol.toLowerCase();
    parsed.hostname = parsed.hostname.toLowerCase();
    const normalized = parsed.toString().replace(/\/+$/, "");
    return normalized || parsed.toString();
  } catch (_error) {
    return text;
  }
}

function buildModelAdapterIdentityKey(adapter) {
  return [
    normalizeBaseURL(adapter.baseURL),
    asString(adapter.modelID),
    adapter.credentialSource === "local-codex" ? "local-codex" : asString(adapter.apiKey),
    asString(adapter.displayName),
    adapter.type === "openai" ? normalizeOpenAIEndpoint(adapter.openAIEndpoint) : "",
  ].join("\n");
}

function hashStringFNV32a(value) {
  let hash = 0x811c9dc5;
  const bytes = new TextEncoder().encode(value);
  for (const byte of bytes) {
    hash ^= byte;
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash.toString(16).padStart(8, "0");
}

// 段序与 Go buildModelAdapterTestRequestHash 一一对应，由 requestHashGolden 测试钉住
export function buildModelAdapterTestRequestHash(source) {
  const adapter = normalizeModelAdapter(source);
  return hashStringFNV32a([
    asString(adapter.type),
    normalizeBaseURL(adapter.baseURL),
    adapter.credentialSource === "local-codex" ? "local-codex" : asString(adapter.apiKey),
    asString(adapter.modelID),
    asString(adapter.displayName),
    adapter.type === "openai" ? asString(adapter.reasoningEffort || "medium") : "",
    adapter.type === "openai" ? normalizeOpenAIEndpoint(adapter.openAIEndpoint) : "",
    adapter.type === "openai" ? (adapter.openAIExtraParamsEnabled ? "1" : "0") : "0",
    adapter.type === "openai" && adapter.openAIExtraParamsEnabled ? asString(adapter.openAIExtraParamsJSON) : "",
    adapter.customHeadersEnabled ? "1" : "0",
    adapter.customHeadersEnabled ? asString(adapter.customHeadersJSON) : "",
    adapter.type === "anthropic" ? (adapter.anthropicExtraParamsEnabled ? "1" : "0") : "0",
    adapter.type === "anthropic" && adapter.anthropicExtraParamsEnabled ? asString(adapter.anthropicExtraParamsJSON) : "",
    String(asPositiveInteger(adapter.contextWindowTokens)),
    String(asPositiveInteger(adapter.maxCompletionTokens)),
    String(asPositiveInteger(adapter.anthropicMaxTokens)),
    adapter.type === "anthropic" ? asString(adapter.anthropicThinkingEffort || ANTHROPIC_THINKING_EFFORT_DEFAULT) : "",
  ].join("\n"));
}

export function formatDuration(value) {
  const durationMS = Math.max(0, Math.round(asNumber(value)));
  if (durationMS < 1000) {
    return `${durationMS} ms`;
  }
  return `${(durationMS / 1000).toFixed(1)} s`;
}

function normalizeModelAdapterTestStatus(value) {
  const text = asString(value).toLowerCase();
  return SUPPORTED_MODEL_ADAPTER_TEST_STATUSES.has(text) ? text : "idle";
}

export function formatModelAdapterTestSummary(source) {
  const result = source && typeof source === "object" ? source : {};
  const status = normalizeModelAdapterTestStatus(result.status);
  if (status === "running") {
    return "测试中...";
  }
  if (status === "error") {
    return asString(result.error) || "模型测试失败";
  }
  if (status !== "success") {
    return "";
  }
  const roundedTPS = Math.max(0, Math.round(asNumber(result.tokensPerSecond)));
  return `${roundedTPS} t/s | 首字 ${formatDuration(result.firstTextTokenMS)}`;
}

export function normalizeModelAdapterTestResult(source) {
  const raw = source && typeof source === "object" ? source : {};
  const status = normalizeModelAdapterTestStatus(raw.status);
  const normalized = {
    adapterID: asString(raw.adapterID),
    requestHash: asString(raw.requestHash),
    status,
    tokensPerSecond: Math.max(0, asNumber(raw.tokensPerSecond)),
    firstTextTokenMS: Math.max(0, Math.round(asNumber(raw.firstTextTokenMS))),
    totalDurationMS: Math.max(0, Math.round(asNumber(raw.totalDurationMS))),
    outputTokens: Math.max(0, Math.round(asNumber(raw.outputTokens))),
    tokensEstimated: asBoolean(raw.tokensEstimated),
    summaryText: asString(raw.summaryText),
    error: asString(raw.error),
    rawResponse: asString(raw.rawResponse),
    testedAt: asString(raw.testedAt),
    // 失败时上游回的 HTTP 状态码（Go 侧 omitempty），没有时为 0。
    httpStatus: Math.max(0, Math.round(asNumber(raw.httpStatus))),
  };
  if (!normalized.summaryText) {
    normalized.summaryText = formatModelAdapterTestSummary(normalized);
  }
  if (status === "error" && !normalized.summaryText) {
    normalized.summaryText = normalized.error || "模型测试失败";
  }
  return normalized;
}

function normalizeModelAdapterTestResults(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source)
    ? source.results
    : source;
  return asArray(raw)
    .map((item) => normalizeModelAdapterTestResult(item))
    .filter((item) => item.adapterID);
}

export function createEmptyModelAdapter() {
  return {
    id: "",
    displayName: "",
    type: "openai",
    baseURL: "",
    apiKey: "",
    // credentialSource 白名单:"" = 普通渠道;"local-codex" = 本机 Codex 账号(Plan 4)。
    credentialSource: "",
    anthropicImagePlacement: ANTHROPIC_IMAGE_PLACEMENT_AUTO,
    tooltipData: "备注",
    modelID: "",
    reasoningEffort: "medium",
    openAIEndpoint: OPENAI_ENDPOINT_RESPONSES,
    promptCacheMode: PROMPT_CACHE_MODE_AUTO,
    openAIExtraParamsEnabled: false,
    openAIExtraParamsJSON: OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
    customHeadersEnabled: false,
    customHeadersJSON: CUSTOM_HEADERS_DEFAULT_JSON,
    anthropicExtraParamsEnabled: false,
    anthropicExtraParamsJSON: EXTRA_PARAMS_DEFAULT_JSON,
    contextWindowTokens: 0,
    maxCompletionTokens: 0,
    anthropicMaxTokens: 0,
    anthropicThinkingEffort: ANTHROPIC_THINKING_EFFORT_DEFAULT,
    thinkingBudgetTokens: 0,
  };
}

// normalizeOpenAIEndpoint 归一化 endpoint 路径。
// 支持三个预设值：/v1/responses、/v1/chat/completions、/custom（自定义路径）。
// 选 /custom 时，用户需在接口地址栏填写完整请求 URL。
function normalizeOpenAIEndpoint(value) {
  const text = asString(value).toLowerCase();
  if (!text) {
    return OPENAI_ENDPOINT_RESPONSES;
  }
  return SUPPORTED_OPENAI_ENDPOINTS.has(text) ? text : "";
}

function isValidOpenAIEndpoint(value) {
  return normalizeOpenAIEndpoint(value) !== "";
}

function normalizePromptCacheMode(value) {
  const text = asString(value).toLowerCase();
  return SUPPORTED_PROMPT_CACHE_MODES.has(text) ? text : PROMPT_CACHE_MODE_AUTO;
}

function normalizeAnthropicImagePlacement(value) {
  const text = asString(value).toLowerCase();
  return SUPPORTED_ANTHROPIC_IMAGE_PLACEMENTS.has(text) ? text : ANTHROPIC_IMAGE_PLACEMENT_AUTO;
}

function validateJSONObject(value, label) {
  const text = asString(value);
  if (!text) {
    return `${label}不能为空`;
  }
  try {
    const parsed = JSON.parse(text);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return `${label}必须是 JSON 对象`;
    }
  } catch (_error) {
    return `${label}必须是合法 JSON 对象`;
  }
  return "";
}

function validateHeadersJSON(value) {
  const objectError = validateJSONObject(value, "自定义请求头 JSON");
  if (objectError) {
    return objectError;
  }
  const parsed = JSON.parse(asString(value));
  for (const [key, item] of Object.entries(parsed)) {
    if (!asString(key)) {
      return "自定义请求头名称不能为空";
    }
    if (typeof item !== "string") {
      return `自定义请求头 ${key} 的值必须是字符串`;
    }
  }
  return "";
}

function validateOpenAIExtraParamsJSON(value) {
  return validateJSONObject(value, "额外参数 JSON");
}

function validateAnthropicExtraParamsJSON(value) {
  return validateJSONObject(value, "Anthropic 额外参数 JSON");
}

export function normalizeModelAdapter(source) {
  const raw = source && typeof source === "object" ? source : {};
  const normalizedType = asString(raw.type).toLowerCase();
  const normalizedReasoningEffort = asString(raw.reasoningEffort || raw.reasoning_effort).toLowerCase();
  const normalizedAnthropicThinkingEffort = asString(
    raw.anthropicThinkingEffort
      ?? raw.anthropic_thinking_effort
      ?? raw.outputConfigEffort
      ?? raw.output_config_effort,
  ).toLowerCase();
  const normalizedOpenAIEndpoint = normalizeOpenAIEndpoint(
    raw.openAIEndpoint ?? raw.openaiEndpoint ?? raw.open_ai_endpoint ?? raw.endpoint,
  );
  const openAIExtraParamsEnabled = normalizedType === "openai"
    ? asBoolean(raw.openAIExtraParamsEnabled ?? raw.openaiExtraParamsEnabled ?? raw.open_ai_extra_params_enabled)
    : false;
  const openAIExtraParamsJSON = normalizedType === "openai"
    ? asString(raw.openAIExtraParamsJSON ?? raw.openaiExtraParamsJSON ?? raw.open_ai_extra_params_json) || OPENAI_EXTRA_PARAMS_DEFAULT_JSON
    : "";
  const customHeadersEnabled = asBoolean(raw.customHeadersEnabled ?? raw.custom_headers_enabled);
  const customHeadersJSON = asString(raw.customHeadersJSON ?? raw.custom_headers_json) || CUSTOM_HEADERS_DEFAULT_JSON;
  const anthropicExtraParamsEnabled = normalizedType === "anthropic"
    ? asBoolean(raw.anthropicExtraParamsEnabled ?? raw.anthropic_extra_params_enabled)
    : false;
  const anthropicExtraParamsJSON = normalizedType === "anthropic"
    ? asString(raw.anthropicExtraParamsJSON ?? raw.anthropic_extra_params_json) || EXTRA_PARAMS_DEFAULT_JSON
    : "";
  return {
    id: asString(raw.id),
    displayName: asString(raw.displayName || raw.name),
    type: SUPPORTED_MODEL_ADAPTER_TYPES.has(normalizedType) ? normalizedType : "",
    baseURL: normalizeBaseURL(raw.baseURL || raw.url),
    apiKey: asString(raw.apiKey || raw.key),
    // credentialSource 白名单:"" = 普通渠道;"local-codex" = 本机 Codex 账号(Plan 4)。
    credentialSource: asString(raw.credentialSource) === "local-codex" ? "local-codex" : "",
    anthropicImagePlacement: normalizedType === "anthropic"
      ? normalizeAnthropicImagePlacement(raw.anthropicImagePlacement ?? raw.anthropic_image_placement)
      : "",
    tooltipData: asString(raw.tooltipData),
    modelID: asString(raw.modelID),
    reasoningEffort: normalizedType === "openai" && SUPPORTED_REASONING_EFFORTS.has(normalizedReasoningEffort)
      ? normalizedReasoningEffort
      : (normalizedType === "openai" ? "medium" : ""),
    openAIEndpoint: normalizedType === "openai" ? normalizedOpenAIEndpoint : "",
    promptCacheMode: normalizedType === "openai"
      ? normalizePromptCacheMode(raw.promptCacheMode ?? raw.prompt_cache_mode)
      : "",
    openAIExtraParamsEnabled,
    openAIExtraParamsJSON,
    customHeadersEnabled,
    customHeadersJSON,
    anthropicExtraParamsEnabled,
    anthropicExtraParamsJSON,
    contextWindowTokens: asPositiveInteger(
      raw.contextWindowTokens ?? raw.context_window_tokens ?? raw.maxInputTokens ?? raw.max_input_tokens,
    ),
    maxCompletionTokens: normalizedType === "openai"
      ? asPositiveInteger(raw.maxCompletionTokens ?? raw.max_completion_tokens ?? raw.max_tokens ?? raw.max_token)
      : 0,
    anthropicMaxTokens: normalizedType === "anthropic"
      ? asPositiveInteger(raw.anthropicMaxTokens ?? raw.anthropic_max_tokens ?? raw.max_tokens)
      : 0,
    anthropicThinkingEffort: normalizedType === "anthropic"
      ? (SUPPORTED_ANTHROPIC_THINKING_EFFORTS.has(normalizedAnthropicThinkingEffort)
        ? normalizedAnthropicThinkingEffort
        : ANTHROPIC_THINKING_EFFORT_DEFAULT)
      : "",
    thinkingBudgetTokens: normalizedType === "anthropic"
      ? asPositiveInteger(raw.thinkingBudgetTokens ?? raw.thinking_budget_tokens)
      : 0,
  };
}

export function createEmptyProviderModel(modelID = "", displayName = "") {
  const id = asString(modelID);
  return {
    id: "",
    modelID: id,
    displayName: asString(displayName) || id,
    tooltipData: asString(displayName) || id || "备注",
    enabled: true,
    reasoningEffort: "medium",
    openAIEndpoint: OPENAI_ENDPOINT_RESPONSES,
    promptCacheMode: PROMPT_CACHE_MODE_AUTO,
    openAIExtraParamsEnabled: false,
    openAIExtraParamsJSON: OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
    anthropicExtraParamsEnabled: false,
    anthropicExtraParamsJSON: EXTRA_PARAMS_DEFAULT_JSON,
    contextWindowTokens: 0,
    maxCompletionTokens: 0,
    anthropicMaxTokens: 0,
    anthropicThinkingEffort: ANTHROPIC_THINKING_EFFORT_DEFAULT,
    thinkingBudgetTokens: 0,
  };
}

export function createEmptyProvider() {
  return {
    id: "",
    displayName: "",
    type: "openai",
    baseURL: "",
    modelsURL: "",
    apiKey: "",
    // credentialSource 白名单:"" = 普通渠道;"local-codex" = 本机 Codex 账号(Plan 4)。
    credentialSource: "",
    anthropicImagePlacement: ANTHROPIC_IMAGE_PLACEMENT_AUTO,
    customHeadersEnabled: false,
    customHeadersJSON: CUSTOM_HEADERS_DEFAULT_JSON,
    models: [],
  };
}

export function normalizeProviderModel(source, providerType = "openai") {
  const raw = source && typeof source === "object" ? source : {};
  const base = createEmptyProviderModel(raw.modelID, raw.displayName);
  const normalizedType = asString(providerType).toLowerCase();
  return {
    ...base,
    id: asString(raw.id),
    modelID: asString(raw.modelID || raw.id),
    displayName: asString(raw.displayName || raw.name || raw.modelID || raw.id),
    tooltipData: asString(raw.tooltipData || raw.displayName || raw.name || raw.modelID || raw.id),
    enabled: asBoolean(raw.enabled, true),
    reasoningEffort: normalizedType === "openai" && SUPPORTED_REASONING_EFFORTS.has(asString(raw.reasoningEffort).toLowerCase())
      ? asString(raw.reasoningEffort).toLowerCase()
      : (normalizedType === "openai" ? "medium" : ""),
    openAIEndpoint: normalizedType === "openai"
      ? normalizeOpenAIEndpoint(raw.openAIEndpoint ?? raw.endpoint)
      : "",
    promptCacheMode: normalizedType === "openai"
      ? normalizePromptCacheMode(raw.promptCacheMode ?? raw.prompt_cache_mode)
      : "",
    openAIExtraParamsEnabled: normalizedType === "openai" && asBoolean(raw.openAIExtraParamsEnabled),
    openAIExtraParamsJSON: normalizedType === "openai"
      ? asString(raw.openAIExtraParamsJSON) || OPENAI_EXTRA_PARAMS_DEFAULT_JSON
      : "",
    anthropicExtraParamsEnabled: normalizedType === "anthropic" && asBoolean(raw.anthropicExtraParamsEnabled),
    anthropicExtraParamsJSON: normalizedType === "anthropic"
      ? asString(raw.anthropicExtraParamsJSON) || EXTRA_PARAMS_DEFAULT_JSON
      : "",
    contextWindowTokens: asPositiveInteger(raw.contextWindowTokens),
    maxCompletionTokens: normalizedType === "openai" ? asPositiveInteger(raw.maxCompletionTokens) : 0,
    anthropicMaxTokens: normalizedType === "anthropic" ? asPositiveInteger(raw.anthropicMaxTokens) : 0,
    anthropicThinkingEffort: normalizedType === "anthropic" && SUPPORTED_ANTHROPIC_THINKING_EFFORTS.has(asString(raw.anthropicThinkingEffort).toLowerCase())
      ? asString(raw.anthropicThinkingEffort).toLowerCase()
      : (normalizedType === "anthropic" ? ANTHROPIC_THINKING_EFFORT_DEFAULT : ""),
    thinkingBudgetTokens: normalizedType === "anthropic" ? asPositiveInteger(raw.thinkingBudgetTokens) : 0,
  };
}

export function normalizeProvider(source) {
  const raw = source && typeof source === "object" ? source : {};
  const providerType = asString(raw.type).toLowerCase();
  const normalizedType = SUPPORTED_MODEL_ADAPTER_TYPES.has(providerType) ? providerType : "";
  return {
    id: asString(raw.id),
    displayName: asString(raw.displayName || raw.name),
    type: normalizedType,
    baseURL: normalizeBaseURL(raw.baseURL || raw.url),
    modelsURL: normalizeBaseURL(raw.modelsURL || raw.modelsUrl),
    apiKey: asString(raw.apiKey || raw.key),
    // credentialSource 白名单:"" = 普通渠道;"local-codex" = 本机 Codex 账号(Plan 4)。
    credentialSource: asString(raw.credentialSource) === "local-codex" ? "local-codex" : "",
    anthropicImagePlacement: normalizedType === "anthropic"
      ? normalizeAnthropicImagePlacement(raw.anthropicImagePlacement ?? raw.anthropic_image_placement)
      : "",
    customHeadersEnabled: asBoolean(raw.customHeadersEnabled),
    customHeadersJSON: asString(raw.customHeadersJSON) || CUSTOM_HEADERS_DEFAULT_JSON,
    models: asArray(raw.models).map((model) => normalizeProviderModel(model, normalizedType || "openai")),
  };
}

export function normalizeProviders(source) {
  return asArray(source).map((provider) => normalizeProvider(provider));
}

export function providersFromModelAdapters(source) {
  const providers = [];
  const indexes = new Map();
  for (const adapter of normalizeModelAdapters(source)) {
    let key = [
      adapter.type,
      adapter.baseURL,
      adapter.apiKey,
      adapter.credentialSource,
      adapter.anthropicImagePlacement,
      String(adapter.customHeadersEnabled),
      adapter.customHeadersJSON,
    ].join("\n");
    let providerIndex = indexes.get(key);
    if (providerIndex !== undefined && providers[providerIndex].models.some((model) => model.modelID === adapter.modelID)) {
      key = `${key}\nlegacy-duplicate:${adapter.id || buildModelAdapterIdentityKey(adapter)}`;
      providerIndex = indexes.get(key);
    }
    if (providerIndex === undefined) {
      providerIndex = providers.length;
      indexes.set(key, providerIndex);
      providers.push({
        ...createEmptyProvider(),
        displayName: adapter.displayName || adapter.type,
        type: adapter.type,
        baseURL: adapter.baseURL,
        apiKey: adapter.apiKey,
        credentialSource: adapter.credentialSource,
        anthropicImagePlacement: adapter.anthropicImagePlacement,
        customHeadersEnabled: adapter.customHeadersEnabled,
        customHeadersJSON: adapter.customHeadersJSON,
        models: [],
      });
    }
    providers[providerIndex].models.push(normalizeProviderModel({
      ...adapter,
      enabled: true,
    }, adapter.type));
  }
  return providers;
}

export function flattenProvidersToModelAdapters(source) {
  const adapters = [];
  for (const provider of normalizeProviders(source)) {
    for (const model of provider.models) {
      if (!model.enabled) {
        continue;
      }
      adapters.push(normalizeModelAdapter({
        ...model,
        id: "",
        type: provider.type,
        baseURL: provider.baseURL,
        apiKey: provider.apiKey,
        credentialSource: provider.credentialSource,
        anthropicImagePlacement: provider.anthropicImagePlacement,
        customHeadersEnabled: provider.customHeadersEnabled,
        customHeadersJSON: provider.customHeadersJSON,
      }));
    }
  }
  return adapters;
}

export function validateProviders(source) {
  const providers = normalizeProviders(source);
  const seenProviderIDs = new Set();
  for (const [providerIndex, provider] of providers.entries()) {
    const prefix = `Provider ${providerIndex + 1}`;
    if (!provider.displayName) {
      return `${prefix} 的显示名称不能为空`;
    }
    if (!SUPPORTED_MODEL_ADAPTER_TYPES.has(provider.type)) {
      return `${prefix} 的类型仅支持 OpenAI 或 Anthropic`;
    }
    if (!provider.baseURL) {
      return `${prefix} 的接口地址不能为空`;
    }
    if (provider.credentialSource !== "local-codex" && !provider.apiKey) {
      return `${prefix} 的访问密钥不能为空`;
    }
    if (provider.customHeadersEnabled) {
      const headersError = validateHeadersJSON(provider.customHeadersJSON);
      if (headersError) {
        return `${prefix} 的 ${headersError}`;
      }
    }
    if (provider.id && seenProviderIDs.has(provider.id)) {
      return "Provider ID 不能重复";
    }
    if (provider.id) {
      seenProviderIDs.add(provider.id);
    }
    const enabledModels = provider.models.filter((model) => model.enabled);
    if (enabledModels.length === 0) {
      return `${prefix} 至少需要启用一个模型`;
    }
    const seenModelIDs = new Set();
    for (const model of provider.models) {
      if (!model.modelID) {
        return `${prefix} 中存在空的模型标识`;
      }
      if (seenModelIDs.has(model.modelID)) {
        return `${prefix} 中的模型 ${model.modelID} 重复`;
      }
      seenModelIDs.add(model.modelID);
    }
  }
  const adaptersError = validateModelAdapters(flattenProvidersToModelAdapters(providers));
  return adaptersError;
}

export async function discoverProviderModels(provider) {
  const normalized = normalizeProvider(provider);
  return discoverProviderModelsRequest({
    type: normalized.type,
    baseURL: normalized.baseURL,
    modelsURL: normalized.modelsURL,
    apiKey: normalized.apiKey,
    credentialSource: normalized.credentialSource,
    customHeadersEnabled: normalized.customHeadersEnabled,
    customHeadersJSON: normalized.customHeadersJSON,
  });
}

export function normalizeModelAdapters(source) {
  return asArray(source).map((item) => normalizeModelAdapter(item));
}

export function validateModelAdapters(source) {
  const adapters = normalizeModelAdapters(source);
  const seenIdentityKeys = new Set();
  for (const [index, adapter] of adapters.entries()) {
    const prefix = `模型 ${index + 1}`;
    if (!adapter.displayName) {
      return `${prefix} 的显示名称不能为空`;
    }
    if (!SUPPORTED_MODEL_ADAPTER_TYPES.has(adapter.type)) {
      return `${prefix} 的类型仅支持 OpenAI 或 Anthropic`;
    }
    if (!adapter.baseURL) {
      return `${prefix} 的接口地址不能为空`;
    }
    if (adapter.credentialSource !== "local-codex" && !adapter.apiKey) {
      return `${prefix} 的访问密钥不能为空`;
    }
    if (!adapter.tooltipData) {
      return `${prefix} 的悬停提示不能为空`;
    }
    if (!adapter.modelID) {
      return `${prefix} 的模型标识不能为空`;
    }
    if (adapter.type === "openai" && !SUPPORTED_REASONING_EFFORTS.has(adapter.reasoningEffort)) {
      return `${prefix} 的推理强度仅支持 low、medium、high、xhigh、max`;
    }
    if (adapter.type === "openai" && !isValidOpenAIEndpoint(adapter.openAIEndpoint)) {
      return `${prefix} 的 OpenAI 端点仅支持 /v1/responses、/v1/chat/completions 或以 / 开头的自定义路径`;
    }
    if (adapter.type === "openai" && adapter.openAIExtraParamsEnabled) {
      const extraParamsError = validateOpenAIExtraParamsJSON(adapter.openAIExtraParamsJSON);
      if (extraParamsError) {
        return `${prefix} 的 ${extraParamsError}`;
      }
    }
    if (adapter.customHeadersEnabled) {
      const customHeadersError = validateHeadersJSON(adapter.customHeadersJSON);
      if (customHeadersError) {
        return `${prefix} 的 ${customHeadersError}`;
      }
    }
    if (adapter.type === "anthropic" && adapter.anthropicExtraParamsEnabled) {
      const extraParamsError = validateAnthropicExtraParamsJSON(adapter.anthropicExtraParamsJSON);
      if (extraParamsError) {
        return `${prefix} 的 ${extraParamsError}`;
      }
    }
    if (adapter.type === "anthropic" && !SUPPORTED_ANTHROPIC_THINKING_EFFORTS.has(adapter.anthropicThinkingEffort)) {
      return `${prefix} 的 Anthropic 思考强度仅支持 low、medium、high、xhigh、max`;
    }
    if (adapter.contextWindowTokens && (!Number.isInteger(adapter.contextWindowTokens) || adapter.contextWindowTokens <= 0)) {
      return `${prefix} 的上下文窗口必须为正整数`;
    }
    if (adapter.maxCompletionTokens && (!Number.isInteger(adapter.maxCompletionTokens) || adapter.maxCompletionTokens <= 0)) {
      return `${prefix} 的最大输出 Token 必须为正整数`;
    }
    if (adapter.anthropicMaxTokens && (!Number.isInteger(adapter.anthropicMaxTokens) || adapter.anthropicMaxTokens <= 0)) {
      return `${prefix} 的最大输出 Token 必须为正整数`;
    }
    if (adapter.thinkingBudgetTokens && (!Number.isInteger(adapter.thinkingBudgetTokens) || adapter.thinkingBudgetTokens <= 0)) {
      return `${prefix} 的思考预算 Token 必须为正整数`;
    }
    const dedupeKey = buildModelAdapterIdentityKey(adapter);
    if (seenIdentityKeys.has(dedupeKey)) {
      return `模型渠道重复，请检查 url、modelID、apiKey、displayName、endpoint 组合`;
    }
    seenIdentityKeys.add(dedupeKey);
  }
  return "";
}

function validateConfigPayload(payload) {
  if (!SUPPORTED_ROUTE_MODES.has(normalizeRouteMode(payload?.routing?.mode, ""))) {
    return "运行模式仅支持 local 或 upstream";
  }
  return "";
}

function canUseLocalStorage() {
  return typeof window !== "undefined" && typeof window.localStorage !== "undefined";
}

function delay(ms) {
  return new Promise((resolve) => {
    window.setTimeout(resolve, Math.max(0, ms));
  });
}

function createEmptyHomeMetrics() {
  return {
    providerCallsTotal: 0,
    turnsTotal: 0,
    validTurnsTotal: 0,
    invalidTurnsTotal: 0,
    requestTokensTotal: 0,
    promptTokensTotal: 0,
    cacheReadTokens: 0,
    cacheWriteTokens: 0,
    cacheHitRate: null,
    cache: normalizeHomeCacheMetrics(null),
    recentCache: normalizeHomeCacheWindows(null),
    updatedAt: "",
    daily: [],
    models: [],
    recentEvents: [],
  };
}

function loadCachedState() {
  if (!canUseLocalStorage()) {
    return {};
  }

  try {
    const raw = window.localStorage.getItem(APP_STATE_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") {
      return {};
    }
    return parsed;
  } catch (_error) {
    return {};
  }
}

function normalizeConfig(source) {
  const raw = source && typeof source === "object" ? source : {};
  const routing = raw.routing && typeof raw.routing === "object" ? raw.routing : {};
  const homeMetrics = raw.homeMetrics && typeof raw.homeMetrics === "object" ? raw.homeMetrics : {};
  const modelAdapters = normalizeModelAdapters(raw.modelAdapters);
  const providers = normalizeProviders(raw.providers);
  // clients 是客户端绑定权威状态,此处镜像 Go 侧归一化(clientBindings.js 与
  // types.go normalizeClients 一一对应),保证 UI 可安全读取两个固定客户端的完整结构。
  const clients = normalizeClients(raw.clients);
  return {
    log: asBoolean(raw.log),
    providerStreamIdleTimeout: asPositiveInteger(raw.providerStreamIdleTimeout),
    backendListenAddr: asString(raw.configBackendListenAddr) || asString(raw.backendListenAddr),
    proxyListenAddr: asString(raw.configProxyListenAddr) || asString(raw.proxyListenAddr),
    relayListenAddr: asString(raw.relayListenAddr),
    providers: providers.length > 0 ? providers : providersFromModelAdapters(modelAdapters),
    modelAdapters,
    clients,
    routing: {
      mode: normalizeRouteMode(routing.mode),
    },
    homeMetrics: {
      includeCacheWriteInHitRate: asBoolean(homeMetrics.includeCacheWriteInHitRate),
    },
    lastAgentModelHash: asString(raw.lastAgentModelHash),
  };
}

function asNullableRate(value) {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  return null;
}

function normalizeHomeCacheMetrics(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    observedCalls: asPositiveInteger(raw.observedCalls),
    unknownCalls: asPositiveInteger(raw.unknownCalls),
    writeObservedCalls: asPositiveInteger(raw.writeObservedCalls),
    writeUnknownCalls: asPositiveInteger(raw.writeUnknownCalls),
    completeObservedCalls: asPositiveInteger(raw.completeObservedCalls),
    observedInputTokens: asPositiveInteger(raw.observedInputTokens),
    observedCacheReadTokens: asPositiveInteger(raw.observedCacheReadTokens),
    completeInputTokens: asPositiveInteger(raw.completeInputTokens),
    completeCacheReadTokens: asPositiveInteger(raw.completeCacheReadTokens),
    completeCacheWriteTokens: asPositiveInteger(raw.completeCacheWriteTokens),
    unknownPromptTokens: asPositiveInteger(raw.unknownPromptTokens),
    legacyUnknownCalls: asPositiveInteger(raw.legacyUnknownCalls),
    legacyUnknownPromptTokens: asPositiveInteger(raw.legacyUnknownPromptTokens),
    legacyInputTokens: asPositiveInteger(raw.legacyInputTokens),
    legacyCacheReadTokens: asPositiveInteger(raw.legacyCacheReadTokens),
    legacyCacheWriteTokens: asPositiveInteger(raw.legacyCacheWriteTokens),
    hitRate: asNullableRate(raw.hitRate),
    hitRateWithWrite: asNullableRate(raw.hitRateWithWrite),
    coverage: asNullableRate(raw.coverage),
    writeCoverage: asNullableRate(raw.writeCoverage),
    completeCoverage: asNullableRate(raw.completeCoverage),
    legacyHitRate: asNullableRate(raw.legacyHitRate),
  };
}

function normalizeHomeCacheWindow(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    providerCalls: asPositiveInteger(raw.providerCalls),
    cache: normalizeHomeCacheMetrics(raw.cache),
  };
}

function normalizeHomeCacheWindows(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    last24Hours: normalizeHomeCacheWindow(raw.last24Hours),
    last7Days: normalizeHomeCacheWindow(raw.last7Days),
    lastN: normalizeHomeCacheWindow(raw.lastN),
    lastNLimit: asPositiveInteger(raw.lastNLimit),
  };
}

// 轮次口径按 usage.json 原样透出：valid = 回合正常收尾，invalid = 中途出错，
// 两者都是真实信号，用量页与中继页都直接依赖它们，不再折算成 providerCalls。
function normalizeHomeMetricsModel(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    model: asString(raw.model),
    provider: asString(raw.provider),
    providerCalls: asPositiveInteger(raw.providerCalls),
    inputTokens: asPositiveInteger(raw.inputTokens),
    outputTokens: asPositiveInteger(raw.outputTokens),
    cacheReadTokens: asPositiveInteger(raw.cacheReadTokens),
    cacheWriteTokens: asPositiveInteger(raw.cacheWriteTokens),
    totalTokens: asPositiveInteger(raw.totalTokens),
    promptTokensTotal: asPositiveInteger(raw.promptTokensTotal),
    requestTokensTotal: asPositiveInteger(raw.requestTokensTotal),
    cacheHitRate: asNullableRate(raw.cacheHitRate),
    cache: normalizeHomeCacheMetrics(raw.cache),
  };
}

function normalizeHomeMetricsEvent(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    at: asString(raw.at),
    model: asString(raw.model),
    provider: asString(raw.provider),
    resolvedChannelID: asString(raw.resolvedChannelID),
    resolvedModelID: asString(raw.resolvedModelID),
    endpoint: asString(raw.endpoint),
    requestPath: asString(raw.requestPath),
    cacheDomainID: asString(raw.cacheDomainID),
    cacheRouteID: asString(raw.cacheRouteID),
    cachePolicy: asString(raw.cachePolicy),
    canonicalBodyHash: asString(raw.canonicalBodyHash),
    stableFrontierHash: asString(raw.stableFrontierHash),
    stableFrontierPath: asString(raw.stableFrontierPath),
    cacheResetReason: asString(raw.cacheResetReason),
    inputTokens: asPositiveInteger(raw.inputTokens),
    outputTokens: asPositiveInteger(raw.outputTokens),
    cacheReadTokens: asPositiveInteger(raw.cacheReadTokens),
    cacheWriteTokens: asPositiveInteger(raw.cacheWriteTokens),
    totalTokens: asPositiveInteger(raw.totalTokens),
    cacheReadPresent: asBoolean(raw.cacheReadPresent),
    cacheWritePresent: asBoolean(raw.cacheWritePresent),
    legacyUnknown: asBoolean(raw.legacyUnknown),
    breakpointCount: asPositiveInteger(raw.breakpointCount),
    expectedCacheRead: asBoolean(raw.expectedCacheRead),
    actualCacheRead: asBoolean(raw.actualCacheRead),
    previousFrontierMatched: asBoolean(raw.previousFrontierMatched),
  };
}

function normalizeHomeMetricsDay(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    date: asString(raw.date),
    providerCalls: asPositiveInteger(raw.providerCalls),
    turnsTotal: asPositiveInteger(raw.turnsTotal),
    validTurnsTotal: asPositiveInteger(raw.validTurnsTotal),
    invalidTurnsTotal: asPositiveInteger(raw.invalidTurnsTotal),
    inputTokens: asPositiveInteger(raw.inputTokens),
    outputTokens: asPositiveInteger(raw.outputTokens),
    cacheReadTokens: asPositiveInteger(raw.cacheReadTokens),
    cacheWriteTokens: asPositiveInteger(raw.cacheWriteTokens),
    totalTokens: asPositiveInteger(raw.totalTokens),
    promptTokensTotal: asPositiveInteger(raw.promptTokensTotal),
    requestTokensTotal: asPositiveInteger(raw.requestTokensTotal),
    cacheHitRate: asNullableRate(raw.cacheHitRate),
    cache: normalizeHomeCacheMetrics(raw.cache),
    models: asArray(raw.models).map((model) => normalizeHomeMetricsModel(model)),
  };
}

function normalizeHomeMetrics(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    providerCallsTotal: asPositiveInteger(raw.providerCallsTotal),
    turnsTotal: asPositiveInteger(raw.turnsTotal),
    validTurnsTotal: asPositiveInteger(raw.validTurnsTotal),
    invalidTurnsTotal: asPositiveInteger(raw.invalidTurnsTotal),
    requestTokensTotal: asPositiveInteger(raw.requestTokensTotal),
    promptTokensTotal: asPositiveInteger(raw.promptTokensTotal),
    cacheReadTokens: asPositiveInteger(raw.cacheReadTokens),
    cacheWriteTokens: asPositiveInteger(raw.cacheWriteTokens),
    cacheHitRate: asNullableRate(raw.cacheHitRate),
    cache: normalizeHomeCacheMetrics(raw.cache),
    recentCache: normalizeHomeCacheWindows(raw.recentCache),
    updatedAt: asString(raw.updatedAt),
    daily: asArray(raw.daily).map((day) => normalizeHomeMetricsDay(day)),
    models: asArray(raw.models).map((model) => normalizeHomeMetricsModel(model)),
    recentEvents: asArray(raw.recentEvents).map((event) => normalizeHomeMetricsEvent(event)),
  };
}

function applyHomeMetrics(raw) {
  appState.homeMetrics = normalizeHomeMetrics(raw);
  appState.homeMetricsError = "";
}

function buildConfigPayload(source = appState) {
  const normalized = normalizeConfig(source);
  const effectiveAdapters = flattenProvidersToModelAdapters(normalized.providers);
  return {
    log: normalized.log,
    providerStreamIdleTimeout: normalized.providerStreamIdleTimeout,
    backendListenAddr: normalized.backendListenAddr,
    proxyListenAddr: normalized.proxyListenAddr,
    relayListenAddr: normalized.relayListenAddr,
    providers: normalized.providers.map((provider) => ({
      ...provider,
      models: provider.models.map((model) => ({ ...model })),
    })),
    modelAdapters: effectiveAdapters.map(({ id, ...adapter }) => adapter),
    clients: normalized.clients,
    routing: normalized.routing,
    homeMetrics: normalized.homeMetrics,
    lastAgentModelHash: normalized.lastAgentModelHash,
  };
}

function applyConfigToState(config, { modelAdaptersOnly = false } = {}) {
  const normalized = normalizeConfig(config);
  if (modelAdaptersOnly) {
    appState.providers = normalized.providers;
    appState.modelAdapters = normalized.modelAdapters;
    return normalized;
  }
  appState.providers = normalized.providers;
  appState.modelAdapters = normalized.modelAdapters;
  appState.configBackendListenAddr = normalized.backendListenAddr;
  appState.configProxyListenAddr = normalized.proxyListenAddr;
  appState.clients = normalized.clients;
  appState.routingMode = normalized.routing.mode;
  appState.includeCacheWriteInHitRate = normalized.homeMetrics.includeCacheWriteInHitRate;
  return normalized;
}

async function loadPersistedUserConfig() {
  return normalizeConfig(await loadUserConfig());
}

async function persistConfigPayload(config, { modelAdaptersOnly = false } = {}) {
  const payload = buildConfigPayload(config);
  const configValidationError = validateConfigPayload(payload);
  if (configValidationError) {
    return {
      ok: false,
      error: configValidationError,
    };
  }
  const providerValidationError = validateProviders(payload.providers);
  if (providerValidationError) {
    return {
      ok: false,
      error: providerValidationError,
    };
  }
  const clientsValidationError = validateClients(payload.clients, payload.providers);
  if (clientsValidationError) {
    return {
      ok: false,
      error: clientsValidationError,
    };
  }
  const validationError = validateModelAdapters(payload.modelAdapters);
  if (validationError) {
    return {
      ok: false,
      error: validationError,
    };
  }

  appState.configSaving = true;
  const savingOverUnloadable = appState.configHealth.degraded;
  try {
    await saveUserConfig(payload);
    const persisted = await loadPersistedUserConfig();
    applyConfigToState(persisted, { modelAdaptersOnly });
    // 降级态下这次保存覆盖了无法加载的原文件:立即刷新,横幅换成副本提示,不等 10 秒心跳。
    if (savingOverUnloadable) {
      await syncServiceState().catch(() => {});
    }
    return {
      ok: true,
      error: "",
    };
  } catch (error) {
    return {
      ok: false,
      error: toUserError(error),
    };
  } finally {
    appState.configSaving = false;
  }
}

// createEmptyCursorCAStatus / normalizeCursorCAStatus 镜像 internal/client.CursorCAStatus 的 JSON 形状
// (platform/supported/trusted/probeFailed/fingerprint/notAfter/orphans/legacyShared/lastError/state)。
// state 是后端 DeriveCursorCAState 的结果,随结构体一起下发——前端只转发,不再重算一遍:
// 派生是对已在服务端采集好的结构体做的纯计算,没有理由在两侧各写一份判定逻辑。
function createEmptyCursorCAStatus() {
  return {
    platform: "",
    supported: false,
    trusted: false,
    probeFailed: false,
    fingerprint: "",
    notAfter: "",
    orphans: [],
    legacyShared: [],
    lastError: "",
    // 空串 = 还没探测回来。界面状态色经 cursorCAState 的 || "unsupported" 兜底,
    // 开始使用清单据此区分「未知」与「未安装」,避免启动时闪现。
    state: "",
  };
}

function normalizeCursorCAStatus(source) {
  const raw = source && typeof source === "object" ? source : {};
  return {
    platform: asString(raw.platform),
    supported: asBoolean(raw.supported),
    trusted: asBoolean(raw.trusted),
    probeFailed: asBoolean(raw.probeFailed),
    fingerprint: asString(raw.fingerprint),
    notAfter: asString(raw.notAfter),
    orphans: asArray(raw.orphans).map((item) => asString(item)).filter(Boolean),
    legacyShared: asArray(raw.legacyShared).map((item) => asString(item)).filter(Boolean),
    lastError: asString(raw.lastError),
    state: asString(raw.state),
  };
}

// syncCursorCAStatus 只在四个时机被调用:应用启动序列(bootstrapAppState)、
// Cursor 页 onMounted、证书安装/移除操作之后、proxy:state 事件之后——
// 绝不能挂进 GetState / 10 秒心跳(每次都要 fork security/certutil 子进程)。
// 证书状态本身也绝不进 localStorage:跨进程轮换 CA 后,缓存的旧指纹会与实际状态对不上,
// 与 relayRunning 同规矩。探测失败保持上一次状态，不影响已有判定。
//
// 启动序列必须发起这次同步:侧栏(MainLayout)、中继页、Cursor 页三处消费者共读
// cursorCAState,但历史上只有进过 Cursor 页才会触发探测。服务自启动后用户若先看
// 中继页,cursorCAStatus 会停在默认值、派生成 unsupported,侧栏与中继页却把它当
// "转发中"展示——界面宣称接管、实际状态未知。
export function applyCursorCAStatus(status) {
  appState.cursorCAStatus = normalizeCursorCAStatus(status);
}

export async function syncCursorCAStatus() {
  try {
    applyCursorCAStatus(await getCursorCAStatusApi());
    return { ok: true, error: "" };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  }
}

// 降级解除后(后端热重载了修好的文件,但不通知前端)界面上仍是降级期间的配置,先完整重载才能写盘。
const configRecoveryReload = createRecoveryReload(() => reloadUserConfig());

function applyProxyState(raw) {
  const state = raw && typeof raw === "object" ? raw : {};
  appState.backendRunning = asBoolean(state.backendRunning);
  appState.proxyRunning = asBoolean(state.proxyRunning ?? state.running);
  appState.serviceRunning = appState.proxyRunning;
  appState.serviceLastError = asString(state.lastError);
  const previousHealth = appState.configHealth;
  appState.configHealth = configHealthFromState(state);
  if (configRecovered(previousHealth, appState.configHealth)) {
    configRecoveryReload.mark();
  }
  appState.backendListenAddr = asString(state.backendListenAddr);
  appState.proxyListenAddr = asString(state.proxyListenAddr || state.listenAddr);
  appState.serviceListenAddr = appState.proxyListenAddr;
  appState.relayListenAddr = asString(state.relayListenAddr);
  appState.relayRunning = asBoolean(state.relayRunning);
  appState.netProxySource = asString(state.netProxySource);
  appState.netProxyActive = asBoolean(state.netProxyActive);
  appState.netProxyUsingSystem = asBoolean(state.netProxyUsingSystem);
  appState.netProxyUsingEnv = asBoolean(state.netProxyUsingEnv);
  appState.netProxyHttp = asString(state.netProxyHttp);
  appState.netProxyHttps = asString(state.netProxyHttps);
  appState.netProxyPacIgnored = asBoolean(state.netProxyPacIgnored);
  appState.netProxyDescription = asString(state.netProxyDescription);
}

function handleProxyStateEvent(event) {
  if (event?.data && typeof event.data === "object") {
    applyProxyState(event.data);
  } else {
    void syncServiceState().catch(() => {});
  }
  // proxy:state 是状态变化推送(启停/授权变化),不是 10 秒心跳,顺带刷新证书态不违反禁令。
  void syncCursorCAStatus().catch(() => {});
}

function handleUserConfigChangedEvent(event) {
  if (event?.data && typeof event.data === "object") {
    applyConfigToState(event.data);
    return;
  }
  void reloadUserConfig().catch(() => {});
}

function applyModelAdapterTestResults(source) {
  const next = {};
  for (const result of normalizeModelAdapterTestResults(source)) {
    next[result.adapterID] = result;
  }
  appState.modelAdapterTestResults = next;
  return next;
}

function handleModelAdapterTestUpdatedEvent(event) {
  if (event?.data) {
    applyModelAdapterTestResults(event.data);
    return;
  }
  void refreshModelAdapterTestResults().catch(() => {});
}

function normalizeUpdateState(value) {
  const text = asString(value).toLowerCase();
  if (["idle", "checking", "downloading", "ready", "installing", "error"].includes(text)) {
    return text;
  }
  return "idle";
}

function applyUpdateSnapshot(raw) {
  const data = raw && typeof raw === "object" ? raw : {};
  const nextState = normalizeUpdateState(data.state ?? appState.updateState);
  appState.updateState = nextState;

  const version = asString(data.version);
  if (version) {
    appState.updateVersion = version;
  } else if (nextState === "idle") {
    appState.updateVersion = "";
  }

  const releaseDate = asString(data.releaseDate);
  if (releaseDate) {
    appState.updateReleaseDate = releaseDate;
  } else if (nextState === "idle") {
    appState.updateReleaseDate = "";
  }

  if (typeof data.releaseNotes === "string") {
    appState.updateReleaseNotes = data.releaseNotes.replace(/\r\n/g, "\n");
  } else if (nextState === "idle") {
    appState.updateReleaseNotes = "";
  }

  if (typeof data.error === "string") {
    appState.updateError = data.error.trim();
  } else if (nextState !== "error") {
    appState.updateError = "";
  }
  // errorCode 只属于这一次失败：旧载荷没有它、非失败事件一律清掉，界面退回原始串。
  appState.updateErrorCode = nextState === "error" ? asString(data.errorCode) : "";

  if (typeof data.message === "string") {
    appState.updateMessage = data.message.trim();
  } else if (!data.prompt) {
    appState.updateMessage = "";
  }

  if (typeof data.downloaded === "number") {
    appState.updateProgressDownloaded = data.downloaded;
  } else if (nextState !== "downloading") {
    appState.updateProgressDownloaded = 0;
  }

  if (typeof data.total === "number") {
    appState.updateProgressTotal = data.total;
  } else if (nextState !== "downloading") {
    appState.updateProgressTotal = 0;
  }

  if (typeof data.percentage === "number") {
    appState.updateProgressPercent = Math.max(0, Math.min(100, data.percentage));
  } else if (nextState !== "downloading") {
    appState.updateProgressPercent = 0;
  }
}

function openUpdatePrompt(kind, payload = {}) {
  appState.updatePromptKind = asString(kind) || "idle";
  appState.updatePromptVisible = true;
  appState.updatePromptBusy = false;
  if (typeof payload.message === "string") {
    appState.updateMessage = payload.message.trim();
  }
  if (typeof payload.error === "string") {
    appState.updateError = payload.error.trim();
  }
}

function handleUpdateStateEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot(data);
  if (asBoolean(data.prompt)) {
    openUpdatePrompt(asString(data.promptKind) || "idle", data);
  }
}

function handleUpdateProgressEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "downloading",
  });
}

function handleUpdateReadyEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "ready",
  });
  if (data.prompt !== false) {
    openUpdatePrompt("ready", data);
  }
}

function handleUpdateErrorEvent(event) {
  const data = event?.data && typeof event.data === "object" ? event.data : {};
  applyUpdateSnapshot({
    ...data,
    state: "error",
  });
  if (asBoolean(data.prompt)) {
    openUpdatePrompt("error", data);
  }
}

function extractErrorMessage(error) {
  if (typeof error === "string") {
    return error.trim();
  }
  if (error && typeof error === "object") {
    return asString(error.message) || asString(error.error);
  }
  return "";
}

const cachedState = loadCachedState();
const cachedConfig = normalizeConfig(cachedState);

export const appState = reactive({
  // license* 是激活授权状态；激活码原文不入 state，只保留服务端返回的脱敏串。
  licenseChecked: false,
  licenseState: "unactivated",
  licenseMaskedKey: "",
  licenseVerifiedUntil: 0,
  licenseEntitlementExpiresAt: 0,
  licenseVerifySoon: false,
  licenseExpired: false,
  licenseRenewalURL: "",
  licenseError: "",
  licenseAnnouncement: "",
  licenseAnnouncementLevel: "",
  appVersion: "",
  providers: cachedConfig.providers,
  modelAdapters: cachedConfig.modelAdapters,
  clients: cachedConfig.clients,
  // 接管客户端的引擎探测态(漂移 / 快照损坏),由侧栏心跳统一写入,
  // 中继页与客户端页共读同一份,避免每个页面各起一条 10 秒轮询。
  clientTakeoverStates: {},
  modelAdapterTestResults: {},
  configBackendListenAddr: cachedConfig.backendListenAddr,
  configProxyListenAddr: cachedConfig.proxyListenAddr,
  routingMode: cachedConfig.routing.mode,
  includeCacheWriteInHitRate: cachedConfig.homeMetrics.includeCacheWriteInHitRate,

  serviceRunning: asBoolean(cachedState.serviceRunning),
  backendRunning: asBoolean(cachedState.backendRunning),
  proxyRunning: asBoolean(cachedState.proxyRunning),
  serviceBusy: false,
  serviceLastError: asString(cachedState.serviceLastError),
  serviceListenAddr: asString(cachedState.serviceListenAddr),
  backendListenAddr: asString(cachedState.backendListenAddr),
  proxyListenAddr: asString(cachedState.proxyListenAddr),
  // relay 运行态刻意不进 localStorage:键名与 config 的 relayListenAddr 冲突,
  // 且首个 syncServiceState 心跳即可回填,冷启动短暂空白可接受。
  relayListenAddr: "",
  relayRunning: false,
  // config.yaml 加载状态同样不进 localStorage:只认本进程后端下发的实时值。
  configHealth: configHealthFromState(null),
  // 证书状态同样刻意不进 localStorage:跨进程轮换 CA 后,缓存的旧指纹会显示成当前值。
  cursorCAStatus: createEmptyCursorCAStatus(),
  // cursorCAState 纯转发 cursorCAStatus.state(后端算好的值),不在前端重新派生。
  // 刷新前 state 默认 "unsupported",不影响任何 tone/text 判定。
  cursorCAState: computed(() => appState.cursorCAStatus.state || "unsupported"),
  netProxySource: asString(cachedState.netProxySource),
  netProxyActive: asBoolean(cachedState.netProxyActive),
  netProxyUsingSystem: asBoolean(cachedState.netProxyUsingSystem),
  netProxyUsingEnv: asBoolean(cachedState.netProxyUsingEnv),
  netProxyHttp: asString(cachedState.netProxyHttp),
  netProxyHttps: asString(cachedState.netProxyHttps),
  netProxyPacIgnored: asBoolean(cachedState.netProxyPacIgnored),
  netProxyDescription: asString(cachedState.netProxyDescription),

  configSaving: false,
  homeMetrics: createEmptyHomeMetrics(),
  homeMetricsLoading: false,
  homeMetricsError: "",

  updateState: "idle",
  updateVersion: "",
  updateReleaseDate: "",
  updateReleaseNotes: "",
  updateProgressDownloaded: 0,
  updateProgressTotal: 0,
  updateProgressPercent: 0,
  updateError: "",
  updateErrorCode: "",
  updateMessage: "",
  updatePromptVisible: false,
  updatePromptKind: "idle",
  updatePromptBusy: false,
});

watchSyncEffect(() => {
  if (!canUseLocalStorage()) {
    return;
  }
  try {
    window.localStorage.setItem(
      APP_STATE_STORAGE_KEY,
      JSON.stringify({
        ...buildConfigPayload(),
        serviceRunning: appState.serviceRunning,
        backendRunning: appState.backendRunning,
        proxyRunning: appState.proxyRunning,
        serviceLastError: appState.serviceLastError,
        serviceListenAddr: appState.serviceListenAddr,
        configBackendListenAddr: appState.configBackendListenAddr,
        configProxyListenAddr: appState.configProxyListenAddr,
        backendListenAddr: appState.backendListenAddr,
        proxyListenAddr: appState.proxyListenAddr,
        netProxySource: appState.netProxySource,
        netProxyActive: appState.netProxyActive,
        netProxyUsingSystem: appState.netProxyUsingSystem,
        netProxyUsingEnv: appState.netProxyUsingEnv,
        netProxyHttp: appState.netProxyHttp,
        netProxyHttps: appState.netProxyHttps,
        netProxyPacIgnored: appState.netProxyPacIgnored,
        netProxyDescription: appState.netProxyDescription,
      }),
    );
  } catch (_error) {
    // ignore local persistence failures
  }
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(PROXY_STATE_EVENT, handleProxyStateEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(USER_CONFIG_CHANGED_EVENT, handleUserConfigChangedEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(MODEL_ADAPTER_TEST_UPDATED_EVENT, handleModelAdapterTestUpdatedEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_STATE_EVENT, handleUpdateStateEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_PROGRESS_EVENT, handleUpdateProgressEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_READY_EVENT, handleUpdateReadyEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

watchSyncEffect((onCleanup) => {
  if (typeof window === "undefined") {
    return;
  }
  const unsubscribe = Events.On(UPDATE_ERROR_EVENT, handleUpdateErrorEvent);
  onCleanup(() => {
    unsubscribe();
  });
});

export const appViewState = reactive({
  serviceStatusText: computed(() => {
    if (appState.proxyRunning && appState.backendRunning) {
      return "服务运行中";
    }
    if (appState.backendRunning) {
      return "后端已启动，代理未启动";
    }
    return "服务未启动";
  }),
  // serviceStatusTone: running(绿) / partial(黄) / stopped(灰)，供状态点与文字取色。
  serviceStatusTone: computed(() => {
    if (appState.proxyRunning && appState.backendRunning) {
      return "running";
    }
    if (appState.backendRunning) {
      return "partial";
    }
    return "stopped";
  }),
  serviceButtonText: computed(() => {
    if (appState.serviceBusy) {
      return appState.serviceRunning ? "关闭中..." : "启动中...";
    }
    return appState.serviceRunning ? "关闭服务" : "启动服务";
  }),
});

function localizeUpdateMessage(msg) {
  if (!msg) return "";
  if (/当前已是最新版本/.test(msg)) {
    const match = msg.match(/v?([0-9]+\.[0-9]+\.[0-9]+)/);
    const version = match ? match[1] : appState.appVersion || "...";
    return `当前已是最新版本（v${version}）。`;
  }
  return msg;
}

function localizeReadyContent() {
  const version = appState.updateVersion || appState.appVersion || "...";
  const date = formatReleaseDate(appState.updateReleaseDate);
  const notes = appState.updateReleaseNotes || "";

  return [
    `版本：v${version}`,
    `发布时间：${date}`,
    "",
    notes || "无更新说明",
  ].join("\n");
}

export const updateViewState = reactive({
  footerDownloading: computed(() => appState.updateState === "downloading"),
  footerBusy: computed(() => ["checking", "installing"].includes(appState.updateState)),
  footerVersionLabel: computed(() => `v${appState.appVersion || "..."}`),
  footerProgressText: computed(() => `${Math.round(appState.updateProgressPercent || 0)}%`),
  footerProgressStyle: computed(() => ({
    width: `${Math.max(0, Math.min(100, appState.updateProgressPercent || 0))}%`,
  })),
  promptTitle: computed(() => {
    switch (appState.updatePromptKind) {
      case "ready":
        return "发现新版本";
      case "error":
        return "更新失败";
      default:
        return "检查更新";
    }
  }),
  promptContent: computed(() => {
    switch (appState.updatePromptKind) {
      case "ready":
        return localizeReadyContent();
      case "error":
        return (
          describeUpdateError({
            code: appState.updateErrorCode,
            error: appState.updateError,
            appVersion: appState.appVersion,
          }) ||
          localizeUpdateMessage(appState.updateMessage) ||
          GENERIC_SERVICE_ERROR
        );
      default:
        return localizeUpdateMessage(appState.updateMessage) || localizeUpdateMessage(`当前已是最新版本（v${appState.appVersion || "..."}）。`);
    }
  }),
  promptConfirmText: computed(() => {
    if (appState.updatePromptKind === "ready") {
      return "立即重启更新";
    }
    return "确定";
  }),
  promptCancelText: computed(() => {
    if (appState.updatePromptKind === "ready") {
      return "稍后";
    }
    return "取消";
  }),
  promptShowCancel: computed(() => appState.updatePromptKind === "ready"),
});

export function getModelAdapterTestResultByID(adapterID) {
  const id = asString(adapterID);
  if (!id) {
    return null;
  }
  return appState.modelAdapterTestResults[id] ?? null;
}

export function getModelAdapterTestResult(adapter) {
  const normalized = normalizeModelAdapter(adapter);
  if (normalized.id && appState.modelAdapterTestResults[normalized.id]) {
    return appState.modelAdapterTestResults[normalized.id];
  }
  const requestHash = buildModelAdapterTestRequestHash(normalized);
  return Object.values(appState.modelAdapterTestResults).find((result) => result.requestHash === requestHash) ?? null;
}

export function isModelAdapterTestResultRunning(adapter) {
  return getModelAdapterTestResult(adapter)?.status === "running";
}

export function isModelAdapterTestResultStale(adapter, result) {
  if (!result || !result.requestHash) {
    return false;
  }
  return result.requestHash !== buildModelAdapterTestRequestHash(adapter);
}

export async function refreshModelAdapterTestResults() {
  const results = await getModelAdapterTestResults();
  applyModelAdapterTestResults(results);
  return Object.values(appState.modelAdapterTestResults);
}

export function startModelAdapterTest(adapter) {
  const normalized = normalizeModelAdapter(adapter);
  return testModelAdapter(normalized).then((rawResult) => {
    const result = normalizeModelAdapterTestResult(rawResult);
    if (result.adapterID) {
      appState.modelAdapterTestResults = {
        ...appState.modelAdapterTestResults,
        [result.adapterID]: result,
      };
    }
    return result;
  });
}

export async function runModelAdapterTest(adapter) {
  try {
    return await startModelAdapterTest(adapter);
  } catch (error) {
    await refreshModelAdapterTestResults().catch(() => {});
    throw error;
  }
}

export async function persistUserConfig() {
  const currentConfig = await loadPersistedUserConfig();
  return persistConfigPayload({
    ...currentConfig,
    providers: normalizeProviders(appState.providers),
    modelAdapters: flattenProvidersToModelAdapters(appState.providers),
    clients: normalizeClients(appState.clients),
    routing: {
      mode: appState.routingMode,
    },
    homeMetrics: {
      ...currentConfig.homeMetrics,
      includeCacheWriteInHitRate: appState.includeCacheWriteInHitRate,
    },
  });
}

export async function saveIncludeCacheWriteInHitRate(value) {
  const currentConfig = await loadPersistedUserConfig();
  const previousValue = appState.includeCacheWriteInHitRate;
  const nextValue = asBoolean(value);
  appState.includeCacheWriteInHitRate = nextValue;
  const result = await persistConfigPayload({
    ...currentConfig,
    homeMetrics: {
      ...currentConfig.homeMetrics,
      includeCacheWriteInHitRate: nextValue,
    },
  });
  if (!result.ok) {
    appState.includeCacheWriteInHitRate = previousValue;
  }
  return result;
}

export async function saveRoutingMode(mode) {
  const currentConfig = await loadPersistedUserConfig();
  return persistConfigPayload({
    ...currentConfig,
    routing: {
      mode: normalizeRouteMode(mode),
    },
  });
}

export async function reloadUserConfig(options = {}) {
  const config = await loadPersistedUserConfig();
  applyConfigToState(config, options);
  return config;
}

export async function saveProviderAt(index, provider) {
  const currentConfig = await loadPersistedUserConfig();
  const nextProviders = normalizeProviders(currentConfig.providers);
  const nextProvider = normalizeProvider(provider);
  let targetIndex = nextProvider.id
    ? nextProviders.findIndex((item) => item.id === nextProvider.id)
    : -1;
  if (targetIndex < 0 && !nextProvider.id && index >= 0 && index < nextProviders.length) {
    targetIndex = index;
  }
  if (targetIndex >= 0) {
    nextProviders.splice(targetIndex, 1, nextProvider);
  } else {
    targetIndex = nextProviders.length;
    nextProviders.push(nextProvider);
  }
  const result = await persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: flattenProvidersToModelAdapters(nextProviders),
    },
    { modelAdaptersOnly: true },
  );
  if (!result.ok) {
    return result;
  }
  return {
    ...result,
    index: targetIndex,
    provider: appState.providers[targetIndex] ?? null,
  };
}

export async function deleteProviderAt(index) {
  const currentConfig = await loadPersistedUserConfig();
  const nextProviders = normalizeProviders(currentConfig.providers);
  if (index < 0 || index >= nextProviders.length) {
    return { ok: false, error: "Provider 配置不存在，无法删除" };
  }
  nextProviders.splice(index, 1);
  return persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: flattenProvidersToModelAdapters(nextProviders),
    },
    { modelAdaptersOnly: true },
  );
}

export async function duplicateProviderAt(index) {
  const currentConfig = await loadPersistedUserConfig();
  const nextProviders = normalizeProviders(currentConfig.providers);
  if (index < 0 || index >= nextProviders.length) {
    return { ok: false, error: "Provider 配置不存在，无法复制" };
  }

  const source = normalizeProvider(nextProviders[index]);
  const takenProviderNames = new Set(nextProviders.map((provider) => provider.displayName).filter(Boolean));
  const takenModelNames = nextProviders.flatMap((provider) => provider.models.map((model) => model.displayName).filter(Boolean));
  const duplicateModels = source.models.map((model) => {
    const displayName = buildNextName(takenModelNames, model.displayName || model.modelID || "模型", "模型");
    takenModelNames.push(displayName);
    return {
      ...model,
      id: "",
      displayName,
    };
  });
  const duplicate = {
    ...source,
    id: "",
    displayName: buildNextName(takenProviderNames, source.displayName || "Provider", "Provider"),
    models: duplicateModels,
  };
  nextProviders.splice(index + 1, 0, duplicate);

  return persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: flattenProvidersToModelAdapters(nextProviders),
    },
    { modelAdaptersOnly: true },
  );
}

// buildProviderCloneDraft 生成「复制渠道」的抽屉草稿：只是内存里的深拷贝，不落盘。
// 清空渠道 ID、每个模型的 ID 与 Key（让用户填新 Key）；名称在完整原名后加「 (N)」，
// 避免填回同一个 Key 时撞上 (url, modelID, apiKey, displayName, endpoint) 的 identity 键。
// 本机 Codex 账号只能有一个（Go 侧拒绝第二个），返回 null。
export function buildProviderCloneDraft(source, providers) {
  const base = normalizeProvider(source);
  if (base.credentialSource === "local-codex") {
    return null;
  }
  const existing = normalizeProviders(providers);
  const takenModelNames = new Set(existing.flatMap((provider) => provider.models.map((model) => model.displayName)));
  const models = base.models.map((model) => {
    const displayName = buildCloneName(takenModelNames, model.displayName || model.modelID || "模型");
    takenModelNames.add(displayName);
    return { ...model, id: "", displayName };
  });
  return {
    ...base,
    id: "",
    apiKey: "",
    displayName: buildCloneName(new Set(existing.map((provider) => provider.displayName)), base.displayName || "Provider"),
    models,
  };
}

export async function saveModelAdapterAt(index, adapter) {
  const currentConfig = await loadPersistedUserConfig();
  const nextAdapters = normalizeModelAdapters(currentConfig.modelAdapters);
  const nextAdapter = normalizeModelAdapter(adapter);
  const targetIndex = index >= 0 && index < nextAdapters.length ? index : nextAdapters.length;

  if (index >= 0 && index < nextAdapters.length) {
    nextAdapters.splice(index, 1, nextAdapter);
  } else {
    nextAdapters.push(nextAdapter);
  }

  const nextProviders = providersFromModelAdapters(nextAdapters);
  const result = await persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: nextAdapters,
    },
    { modelAdaptersOnly: true },
  );
  if (!result.ok) {
    return result;
  }
  return {
    ...result,
    index: targetIndex,
    adapter: appState.modelAdapters[targetIndex] ?? null,
  };
}

export async function deleteModelAdapterAt(index) {
  const currentConfig = await loadPersistedUserConfig();
  const nextAdapters = normalizeModelAdapters(currentConfig.modelAdapters);

  if (index < 0 || index >= nextAdapters.length) {
    return {
      ok: false,
      error: "模型配置不存在，无法删除",
    };
  }

  nextAdapters.splice(index, 1);

  const nextProviders = providersFromModelAdapters(nextAdapters);
  return persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: nextAdapters,
    },
    { modelAdaptersOnly: true },
  );
}

function splitDisplayNameSeed(value) {
  const text = asString(value);
  const match = text.match(/^(.*?)(?:\s*[-+](\d+))?$/);
  if (!match) {
    return { base: text, number: 0 };
  }
  const base = asString(match[1]);
  const number = match[2] ? Number(match[2]) : 0;
  return { base, number: Number.isFinite(number) ? number : 0 };
}

function buildNextName(existingNames, sourceName, fallbackName) {
  const { base } = splitDisplayNameSeed(sourceName);
  const fallback = asString(fallbackName) || "配置";
  const nameBase = base || fallback;
  let next = 1;
  const sourceNames = existingNames instanceof Set ? Array.from(existingNames) : asArray(existingNames);
  const taken = new Set(sourceNames.map((name) => asString(name)).filter(Boolean));

  while (taken.has(`${nameBase}-${next}`)) {
    next += 1;
  }
  return `${nameBase}-${next}`;
}

// uniqueProviderDisplayName 预设名没被占用就原样用，撞名时沿用复制渠道的 -N 后缀规则。
export function uniqueProviderDisplayName(name, existingNames) {
  const sourceNames = existingNames instanceof Set ? Array.from(existingNames) : asArray(existingNames);
  const taken = new Set(sourceNames.map((item) => asString(item)).filter(Boolean));
  return taken.has(name) ? buildNextName(taken, name, "Provider") : name;
}

function buildNextDisplayName(existingAdapters, sourceName) {
  return buildNextName(
    normalizeModelAdapters(existingAdapters).map((adapter) => adapter.displayName),
    sourceName || "模型",
    "模型",
  );
}

export async function duplicateModelAdapterAt(index) {
  const currentConfig = await loadPersistedUserConfig();
  const nextAdapters = normalizeModelAdapters(currentConfig.modelAdapters);

  if (index < 0 || index >= nextAdapters.length) {
    return {
      ok: false,
      error: "模型配置不存在，无法复制",
    };
  }

  const source = normalizeModelAdapter(nextAdapters[index]);
  const duplicate = {
    ...source,
    id: "",
    displayName: buildNextDisplayName(nextAdapters, source.displayName || source.modelID || "模型"),
  };

  nextAdapters.splice(index + 1, 0, duplicate);

  const nextProviders = providersFromModelAdapters(nextAdapters);
  return persistConfigPayload(
    {
      ...currentConfig,
      providers: nextProviders,
      modelAdapters: nextAdapters,
    },
    { modelAdaptersOnly: true },
  );
}

export async function syncServiceState() {
  const state = await getProxyState();
  applyProxyState(state);
  return state;
}

export async function syncHomeMetrics() {
  const startedAt = Date.now();
  appState.homeMetricsLoading = true;
  try {
    const summary = await getHomeMetricsSummary();
    applyHomeMetrics(summary);
    return {
      ok: true,
      error: "",
    };
  } catch (error) {
    appState.homeMetricsError = toUserError(error);
    return {
      ok: false,
      error: appState.homeMetricsError,
    };
  } finally {
    const elapsed = Date.now() - startedAt;
    if (elapsed < HOME_METRICS_MIN_LOADING_MS) {
      await delay(HOME_METRICS_MIN_LOADING_MS - elapsed);
    }
    appState.homeMetricsLoading = false;
  }
}

export async function startService() {
  if (appState.serviceBusy) {
    return { ok: false, error: "服务状态更新中，请稍后再试" };
  }
  appState.serviceBusy = true;
  try {
    // config.yaml 无法加载时内存里是后端沿用的配置(启动期为默认配置),与后端一致、无需写盘;
    // 写盘会把用户正在修的原文件覆盖掉。
    if (!appState.configHealth.degraded) {
      // 降级刚解除:先换成磁盘上修好的配置,否则会把降级期间的默认配置写回去。
      if (configRecoveryReload.pending) {
        await configRecoveryReload.settle();
      }
      const saved = await persistUserConfig();
      if (!saved.ok) {
        return saved;
      }
    }
    const state = await startProxyService();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.serviceBusy = false;
  }
}

export async function stopService() {
  if (appState.serviceBusy) {
    return { ok: false, error: "服务状态更新中，请稍后再试" };
  }
  appState.serviceBusy = true;
  try {
    const state = await stopProxyService();
    applyProxyState(state);
    return { ok: true, error: "" };
  } catch (error) {
    await syncServiceState().catch(() => {});
    return { ok: false, error: toUserError(error) };
  } finally {
    appState.serviceBusy = false;
  }
}

export async function toggleService() {
  if (appState.serviceRunning) {
    return stopService();
  }
  return startService();
}

export async function openLocalLogsDirectory() {
  await openLogsDirectory();
}

export async function openConfigWindow() {
  await openConfig();
}

export async function openModelConfigWindow() {
  await openModelConfig();
}

export async function openModelEditorWindow(index, adapter) {
  const adapterJSON = JSON.stringify(normalizeModelAdapter(adapter));
  await openModelEditor(index, adapterJSON);
}

export async function openProviderEditorWindow(index, provider) {
  const providerJSON = JSON.stringify(normalizeProvider(provider));
  await openModelEditor(index, providerJSON);
}

export async function checkForAppUpdates() {
  await checkForUpdates();
}

export function dismissUpdatePrompt() {
  appState.updatePromptVisible = false;
  appState.updatePromptBusy = false;
}

export async function confirmUpdatePrompt() {
  if (appState.updatePromptKind !== "ready") {
    dismissUpdatePrompt();
    return;
  }
  if (appState.updatePromptBusy) {
    return;
  }
  appState.updatePromptBusy = true;
  try {
    await installReadyUpdate();
  } catch (error) {
    appState.updatePromptBusy = false;
    const message = toUserError(error);
    appState.updateError = message;
    openUpdatePrompt("error", { error: message });
  }
}

export function toUserError(error) {
  const message = extractErrorMessage(error);
  return message || GENERIC_SERVICE_ERROR;
}

export async function bootstrapAppState() {
  await ensureLicenseChecked();
  // 先同步服务状态再加载配置:配置健康状态的初值等于「健康」,若先加载配置,
  // 两次调用之间被修好的 config.yaml 会被看成一直健康,降级恢复检测就会落空。
  await syncServiceState().catch(() => {});
  try {
    await reloadUserConfig();
  } catch (_error) {
    // keep cached config if loading fails
  }
  await refreshModelAdapterTestResults().catch(() => {});
  try {
    appState.appVersion = await getAppVersion();
  } catch (_error) {
    appState.appVersion = "";
  }
  // 不 await:证书状态探测要 fork security/certutil 子进程,不该拖慢启动序列
  // 后续步骤或界面首次渲染。失败就保持默认值,派生态会退回 unsupported——
  // 比挂住启动更安全,下一次 proxy:state 事件或用户手动进 Cursor 页会补上。
  void syncCursorCAStatus().catch(() => {});
  await syncHomeMetrics().catch(() => {});
}


// applyLicenseStatus 把后端返回的授权状态写入全局 state。
function applyLicenseStatus(status) {
  const next = status && typeof status === "object" ? status : {};
  appState.licenseState = next.state || "unactivated";
  appState.licenseMaskedKey = next.licenseKey || "";
  appState.licenseVerifiedUntil = Number(next.verifiedUntil) || 0;
  appState.licenseEntitlementExpiresAt = Number(next.entitlementExpiresAt) || 0;
  appState.licenseVerifySoon = Boolean(next.verifySoon);
  appState.licenseExpired = Boolean(next.expired);
  appState.licenseRenewalURL = next.renewalUrl || "";
  appState.licenseError = next.error || "";
  if (next.announcement) {
    appState.licenseAnnouncement = next.announcement;
    appState.licenseAnnouncementLevel = next.announcementLevel || "info";
  }
  appState.licenseChecked = true;
  return appState.licenseState;
}

// licenseCheckPromise 让路由守卫与启动流程共用同一次探测，避免重复请求。
let licenseCheckPromise = null;

export function ensureLicenseChecked() {
  if (appState.licenseChecked) {
    return Promise.resolve(appState.licenseState);
  }
  if (!licenseCheckPromise) {
    licenseCheckPromise = getLicenseStatusApi()
      .then(applyLicenseStatus)
      .catch(() => {
        appState.licenseChecked = true;
        return appState.licenseState;
      })
      .finally(() => {
        licenseCheckPromise = null;
      });
  }
  return licenseCheckPromise;
}

export async function syncLicenseStatus() {
  try {
    applyLicenseStatus(await getLicenseStatusApi());
  } catch (_error) {
    appState.licenseChecked = true;
  }
  return appState.licenseState;
}

export async function activateLicense(code) {
  try {
    const result = await activateLicenseApi(code);
    applyLicenseStatus(result?.status);
    if (result?.error) {
      return {
        ok: false,
        error: result.error,
        devices: result.devices || [],
        deviceLimitReached: Boolean(result.deviceLimitReached),
      };
    }
    return { ok: true, devices: [], deviceLimitReached: false };
  } catch (error) {
    return { ok: false, error: toUserError(error), devices: [], deviceLimitReached: false };
  }
}

export async function refreshLicense() {
  try {
    applyLicenseStatus(await refreshLicenseApi());
    return { ok: true };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  }
}

export async function deactivateLicense() {
  try {
    applyLicenseStatus(await deactivateLicenseApi());
    return { ok: true };
  } catch (error) {
    await syncLicenseStatus();
    return { ok: false, error: toUserError(error) };
  }
}

export async function releaseLicenseDevice(code, deviceId) {
  try {
    await releaseLicenseDeviceApi(code, deviceId);
    return { ok: true };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  }
}

export async function openLicenseRenewalPage() {
  try {
    await openLicenseRenewalPageApi();
    return { ok: true };
  } catch (error) {
    return { ok: false, error: toUserError(error) };
  }
}

// saveClientBinding 整体覆盖单个客户端绑定并持久化。
// 必须走非 modelAdaptersOnly 路径:applyConfigToState 只在该路径回写 appState.clients。
export async function saveClientBinding(clientID, binding) {
  if (!CLIENT_IDS.includes(clientID)) {
    return { ok: false, error: "不支持的客户端" };
  }
  const currentConfig = await loadPersistedUserConfig();
  const nextClients = normalizeClients(currentConfig.clients);
  nextClients[clientID] = normalizeClientBinding(clientID, binding);
  return persistConfigPayload({
    ...currentConfig,
    clients: nextClients,
  });
}
