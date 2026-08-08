<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import Select from "@/components/ui/Select.vue";
import Tooltip from "@/components/ui/Tooltip.vue";
import {
  ANTHROPIC_THINKING_EFFORT_DEFAULT,
  appState,
  createEmptyProvider,
  createEmptyProviderModel,
  CUSTOM_HEADERS_DEFAULT_JSON,
  discoverProviderModels,
  EXTRA_PARAMS_DEFAULT_JSON,
  normalizeProvider,
  OPENAI_ENDPOINT_CHAT_COMPLETIONS,
  OPENAI_ENDPOINT_CUSTOM,
  OPENAI_ENDPOINT_RESPONSES,
  OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
  reloadUserConfig,
  saveProviderAt,
  toUserError,
  validateProviders,
} from "@/state/appState";
import { findPresetByBaseURL, presetHasPlaceholder, PROVIDER_PRESETS } from "@/data/providerPresets";
import { getLocalAccountStatus } from "@/services/clientApi";
import dayjs from "dayjs";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const providerTypes = [
  { label: "OpenAI 兼容", value: "openai", icon: "icon-[bxl--openai]" },
  { label: "Anthropic", value: "anthropic", icon: "icon-[logos--claude-icon]" },
];

const reasoningEffortOptions = [
  { label: "低", value: "low" },
  { label: "中", value: "medium" },
  { label: "高", value: "high" },
  { label: "极高", value: "xhigh" },
  { label: "最高", value: "max" },
];

const openAIEndpointOptions = [
  { label: "/v1/responses", value: OPENAI_ENDPOINT_RESPONSES },
  { label: "/v1/chat/completions", value: OPENAI_ENDPOINT_CHAT_COMPLETIONS },
  { label: "自定义完整请求地址", value: OPENAI_ENDPOINT_CUSTOM },
];

const editorIndex = ref(-1);
const draft = reactive(createEmptyProvider());
const loading = ref(true);
const discoveryLoading = ref(false);
const discoveryError = ref("");
const discoveredEndpoint = ref("");
const searchQuery = ref("");
const showSelectedOnly = ref(false);
const expandedModelID = ref("");
const manualModelID = ref("");
const saveError = ref("");

const selectedPresetId = ref("");

const presetRegionLabels = { global: "国际", cn: "国内", relay: "中转" };

const presetOptions = computed(() =>
  PROVIDER_PRESETS.map((preset) => ({
    label: `${preset.name} · ${presetRegionLabels[preset.region]}`,
    value: preset.id,
  })),
);

const presetPlaceholderHint = computed(() => {
  const preset = PROVIDER_PRESETS.find((item) => item.id === selectedPresetId.value);
  return presetHasPlaceholder(preset)
    ? "该预设地址含 {} 占位符，请替换为厂商分配的值再保存。"
    : "";
});

// applyPreset：预设自动填类型与 BaseURL，用户只需填 Key（spec §3.6）。
function applyPreset(presetId) {
  selectedPresetId.value = presetId;
  const preset = PROVIDER_PRESETS.find((item) => item.id === presetId);
  if (!preset) return;
  if (draft.type !== preset.type) {
    handleProviderTypeChange(preset.type);
  }
  draft.baseURL = preset.baseURL;
  if (!draft.displayName) {
    draft.displayName = preset.name;
  }
}

// 本机账号变体:draft.credentialSource 由 normalizeProvider 镜像带入(appState.js)。
const isLocalAccount = computed(() => draft.credentialSource === "local-codex");
const localAccount = ref(null);
const localAccountExpiresText = computed(() => {
  const unix = Number(localAccount.value?.codex?.expiresAtUnix || 0);
  return unix > 0 ? dayjs(unix * 1000).format("YYYY-MM-DD") : "";
});
// 只读信息区同步展示 codex.status(B1):健康态与失效态需要不同的脊线/告警呈现。
const localAccountStatusOk = computed(() => localAccount.value?.codex?.status === "ok");
const localAccountStatusText = computed(() => (localAccountStatusOk.value ? "健康" : "失效"));

watch(isLocalAccount, async (isLocal) => {
  if (!isLocal || localAccount.value) return;
  try {
    localAccount.value = await getLocalAccountStatus();
  } catch (_error) {
    // 只读信息区拉取失败保持空,不阻塞编辑。
  }
}, { immediate: true });

const title = computed(() => editorIndex.value >= 0 ? (draft.displayName || "管理 Provider") : "新增 Provider");
const selectedModels = computed(() => draft.models.filter((model) => model.enabled));
const visibleModels = computed(() => {
  const query = searchQuery.value.trim().toLowerCase();
  return draft.models.filter((model) => {
    if (showSelectedOnly.value && !model.enabled) return false;
    if (!query) return true;
    return model.modelID.toLowerCase().includes(query)
      || model.displayName.toLowerCase().includes(query);
  });
});
const allVisibleSelected = computed(() =>
  visibleModels.value.length > 0 && visibleModels.value.every((model) => model.enabled),
);
const providerPlaceholder = computed(() =>
  draft.type === "anthropic" ? "https://api.anthropic.com" : "https://api.openai.com/v1",
);

const fieldTips = {
  providerName: "用于在管理界面区分不同供应商，不会发送给上游。",
  baseURL: "模型请求的基础地址。可填写官方地址或兼容中转站地址。",
  modelsURL: "可选。中转站模型列表不是标准 /v1/models 时，在这里填写完整 GET 地址。",
  apiKey: "只保存在本机配置中，拉取列表和模型请求共用。",
};

function normalizeDraftModels() {
  const normalized = normalizeProvider(draft);
  Object.assign(draft, normalized);
}

// 单窗口模式：编辑上下文经路由 query 传递（index=-1 表示新增），
// Provider 数据直接取自共享的 appState，不再经独立窗口 RPC。
async function loadContext() {
  try {
    await reloadUserConfig({ modelAdaptersOnly: true }).catch(() => {});
    const parsedIndex = Number.parseInt(String(route.query.index ?? "-1"), 10);
    const validIndex = Number.isInteger(parsedIndex)
      && parsedIndex >= 0
      && parsedIndex < appState.providers.length;
    editorIndex.value = validIndex ? parsedIndex : -1;
    if (validIndex) {
      Object.assign(draft, normalizeProvider(appState.providers[parsedIndex]));
    } else {
      const type = route.query.type === "anthropic" ? "anthropic" : "openai";
      Object.assign(draft, { ...createEmptyProvider(), type });
    }
    if (!draft.type) draft.type = "openai";
    if (!draft.customHeadersJSON) draft.customHeadersJSON = CUSTOM_HEADERS_DEFAULT_JSON;
  } catch {
    Object.assign(draft, createEmptyProvider());
  } finally {
    loading.value = false;
  }
}

function handleProviderTypeChange(type) {
  if (draft.type === type) return;
  draft.type = type;
  draft.models = draft.models.map((model) => ({
    ...createEmptyProviderModel(model.modelID, model.displayName),
    ...model,
    reasoningEffort: type === "openai" ? (model.reasoningEffort || "medium") : "medium",
    openAIEndpoint: type === "openai" ? (model.openAIEndpoint || OPENAI_ENDPOINT_RESPONSES) : "",
    anthropicThinkingEffort: type === "anthropic"
      ? (model.anthropicThinkingEffort || ANTHROPIC_THINKING_EFFORT_DEFAULT)
      : "",
  }));
  discoveryError.value = "";
  discoveredEndpoint.value = "";
}

function mergeDiscoveredModels(options) {
  const existing = new Map(draft.models.map((model) => [model.modelID, model]));
  const next = options.map((option) => {
    const current = existing.get(option.id);
    if (current) {
      existing.delete(option.id);
      return {
        ...current,
        displayName: current.displayName || option.displayName || option.id,
        tooltipData: current.tooltipData || option.displayName || option.id,
      };
    }
    return {
      ...createEmptyProviderModel(option.id, option.displayName || option.id),
      enabled: false,
    };
  });
  // Keep manually added and temporarily missing provider models.
  for (const model of existing.values()) {
    next.push(model);
  }
  draft.models = next;
}

async function handleDiscoverModels() {
  discoveryError.value = "";
  saveError.value = "";
  discoveryLoading.value = true;
  try {
    const result = await discoverProviderModels(draft);
    const options = Array.isArray(result?.models) ? result.models : [];
    mergeDiscoveredModels(options);
    discoveredEndpoint.value = String(result?.endpoint || "");
    if (options.length === 0) {
      discoveryError.value = "接口返回成功，但没有发现可用模型；可以手工添加模型标识。";
    }
  } catch (error) {
    discoveryError.value = toUserError(error);
  } finally {
    discoveryLoading.value = false;
  }
}

function toggleVisibleModels() {
  const nextEnabled = !allVisibleSelected.value;
  for (const model of visibleModels.value) {
    model.enabled = nextEnabled;
  }
}

function addManualModel() {
  const modelID = manualModelID.value.trim();
  if (!modelID) return;
  const existing = draft.models.find((model) => model.modelID === modelID);
  if (existing) {
    existing.enabled = true;
    expandedModelID.value = existing.modelID;
  } else {
    draft.models.push(createEmptyProviderModel(modelID, modelID));
    expandedModelID.value = modelID;
  }
  manualModelID.value = "";
  searchQuery.value = "";
}

function removeManualModel(model) {
  model.enabled = false;
  if (expandedModelID.value === model.modelID) expandedModelID.value = "";
}

function toggleAdvanced(model) {
  expandedModelID.value = expandedModelID.value === model.modelID ? "" : model.modelID;
}

function setPositiveInteger(model, key, value) {
  const text = String(value || "").trim();
  model[key] = /^\d+$/.test(text) && Number(text) > 0 ? Number(text) : 0;
}

function positiveIntegerValue(model, key) {
  return model[key] > 0 ? String(model[key]) : "";
}

async function persistDraft() {
  normalizeDraftModels();
  const validationError = validateProviders([draft]);
  if (validationError) {
    saveError.value = validationError;
    return false;
  }
  const result = await saveProviderAt(editorIndex.value, draft);
  if (!result.ok) {
    saveError.value = result.error;
    return false;
  }
  if (typeof result.index === "number") editorIndex.value = result.index;
  if (result.provider) Object.assign(draft, normalizeProvider(result.provider));
  saveError.value = "";
  return true;
}

async function handleSave() {
  if (await persistDraft()) {
    router.push("/model-config");
  }
}

function handleCancel() {
  router.push("/model-config");
}

onMounted(loadContext);
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[1180px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">PROVIDER · {{ editorIndex >= 0 ? "编辑" : "新增" }}</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">{{ title }}</h1>
        </div>
        <span class="border border-edge-strong px-3 py-1.5 font-num text-[10.5px] font-semibold text-ink-mute">{{ selectedModels.length }} 个模型已启用</span>
      </div>

      <div v-if="loading" class="flex min-h-[300px] items-center justify-center text-sm text-ink-mute">加载中...</div>

      <div v-else class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[340px_minmax(0,1fr)]">
        <!-- 左：连接信息（分组表单） -->
        <section class="flex flex-col gap-[18px] border border-edge-strong bg-surface p-5 shadow-print lg:sticky lg:top-0">
          <div class="flex flex-col gap-3.5">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">① 连接</div>
            <label v-if="editorIndex < 0" class="flex flex-col gap-1.5">
              <span class="text-[12.5px] font-semibold text-ink-mute">从预设开始 <span class="font-normal text-ink-faint">可选</span></span>
              <Select
                :model-value="selectedPresetId"
                :options="presetOptions"
                placeholder="选择常用厂商 / 中转站…"
                aria-label="Provider 预设"
                @update:model-value="applyPreset"
              />
              <span v-if="presetPlaceholderHint" class="text-[11px] text-warn">{{ presetPlaceholderHint }}</span>
            </label>
            <div class="flex flex-col gap-1.5">
              <span class="text-[12.5px] font-semibold text-ink-mute">Provider 类型</span>
              <SegmentedControl
                :model-value="draft.type"
                :options="providerTypes"
                :disabled="isLocalAccount"
                aria-label="Provider 类型"
                @update:model-value="handleProviderTypeChange"
              />
            </div>
            <label class="flex flex-col gap-1.5">
              <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink-mute"><Tooltip :content="fieldTips.providerName" />显示名称</span>
              <input v-model="draft.displayName" class="h-10 border border-edge-strong bg-surface-base px-3 text-sm outline-none transition-colors focus:border-brand" placeholder="例如：OpenAI 官方" />
            </label>
          </div>

          <div class="flex flex-col gap-3.5 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">② 鉴权与地址</div>
            <div v-if="isLocalAccount" class="flex flex-col gap-2 border border-edge bg-surface-base p-3">
              <div class="flex items-center gap-1.5 text-[12.5px] font-bold text-white">
                本机 Codex 账号(只读)
                <span
                  v-if="localAccount"
                  class="border px-1.5 py-[1px] text-[10px] font-semibold"
                  :class="localAccountStatusOk ? 'border-ok text-ok' : 'border-danger text-danger-soft'"
                >{{ localAccountStatusText }}</span>
              </div>
              <div class="font-num text-[11px] text-ink-mute">
                订阅 {{ localAccount?.codex?.planType || "unknown" }}
                <template v-if="localAccountExpiresText"> · 令牌至 {{ localAccountExpiresText }}</template>
                <template v-if="localAccount?.codex?.source"> · 来源 {{ localAccount.codex.source }}</template>
              </div>
              <div v-if="localAccount && !localAccountStatusOk" class="text-[11px] leading-5 text-danger-soft">登录态已失效或未登录;在终端重新执行 codex login 后回列表页点「重新检测」。</div>
              <div class="text-[11px] leading-5 text-ink-faint">凭据由本机 Codex 登录提供,无需填写 API Key 与 Base URL。该渠道不支持采样参数(temperature/max_tokens 由中继自动剥除)。</div>
            </div>
            <label v-if="!isLocalAccount" class="flex flex-col gap-1.5">
              <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink-mute"><Tooltip :content="fieldTips.apiKey" />API Key</span>
              <Input v-model="draft.apiKey" type="password" allow-visibility-toggle autocomplete="off" placeholder="sk-..." />
            </label>
            <label v-if="!isLocalAccount" class="flex flex-col gap-1.5">
              <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink-mute"><Tooltip :content="fieldTips.baseURL" />请求端点 Base URL</span>
              <input v-model="draft.baseURL" class="h-10 border border-edge-strong bg-surface-base px-3 font-num text-[13px] outline-none transition-colors focus:border-brand" :placeholder="providerPlaceholder" />
              <span class="text-[11px] text-ink-faint">可填写官方地址或兼容中转站地址</span>
            </label>
            <label class="flex flex-col gap-1.5">
              <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink-mute"><Tooltip :content="fieldTips.modelsURL" />模型列表地址 <span class="font-normal text-ink-faint">可选</span></span>
              <input v-model="draft.modelsURL" class="h-10 border border-edge-strong bg-surface-base px-3 font-num text-[13px] outline-none transition-colors focus:border-brand" placeholder="留空自动使用 /v1/models" />
            </label>
          </div>

          <div class="flex flex-col gap-3 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">③ 高级</div>
            <div class="flex items-center justify-between gap-3">
              <div>
                <div class="text-[12.5px] font-semibold text-ink">自定义请求头</div>
                <div class="mt-0.5 text-[11px] leading-5 text-ink-faint">同时用于模型列表发现和模型调用；同名请求头会覆盖默认值。</div>
              </div>
              <label class="flex min-h-10 shrink-0 items-center gap-2 text-xs text-ink-mute">
                <input v-model="draft.customHeadersEnabled" type="checkbox" class="size-4 accent-brand" />启用
              </label>
            </div>
            <textarea
              v-if="draft.customHeadersEnabled"
              v-model="draft.customHeadersJSON"
              rows="4"
              spellcheck="false"
              class="w-full resize-y border border-edge-strong bg-surface-base px-3 py-2 font-num text-xs outline-none transition-colors focus:border-brand"
            ></textarea>
          </div>
        </section>

        <!-- 右：选择模型 -->
        <div class="flex min-w-0 flex-col gap-4">
          <section class="overflow-hidden border border-edge-strong bg-surface shadow-print">
            <div class="border-b border-edge-soft p-4">
              <div class="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
                <div>
                  <h2 class="text-[15px] font-bold text-white">选择模型</h2>
                  <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">已选择 {{ selectedModels.length }} / {{ draft.models.length }}。刷新列表会保留已有选择和高级配置。</p>
                </div>
                <Button variant="default" :disabled="discoveryLoading" @click="handleDiscoverModels">
                  ↻ {{ discoveryLoading ? "正在拉取..." : (draft.models.length ? "刷新模型列表" : "拉取模型列表") }}
                </Button>
              </div>
              <div v-if="discoveredEndpoint" class="mt-2 truncate font-num text-[11px] text-ok" :title="discoveredEndpoint">{{ discoveredEndpoint }}</div>
              <div v-if="discoveryError" class="mt-3 border border-danger-edge bg-danger-tint px-3 py-2 text-xs leading-5 text-danger-soft">{{ discoveryError }}</div>
            </div>

            <div class="grid min-h-[320px] grid-cols-1 xl:grid-cols-[minmax(0,0.85fr)_minmax(0,1.15fr)]">
              <div class="flex min-h-0 min-w-0 flex-col border-b border-edge-soft xl:border-b-0 xl:border-r">
                <div class="flex flex-col gap-2 border-b border-edge-soft p-3">
                  <div class="flex gap-2">
                    <div class="relative min-w-0 flex-1">
                      <span class="icon-[mdi--magnify] absolute left-3 top-1/2 -translate-y-1/2 text-ink-faint"></span>
                      <input v-model="searchQuery" class="h-10 w-full border border-edge-strong bg-surface-base pl-9 pr-3 text-sm outline-none transition-colors focus:border-brand" placeholder="搜索模型" />
                    </div>
                    <button type="button" class="min-h-10 border border-edge-strong px-3 text-xs font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="toggleVisibleModels">
                      {{ allVisibleSelected ? "取消当前" : "选择当前" }}
                    </button>
                  </div>
                  <label class="flex min-h-9 items-center gap-2 text-xs text-ink-mute">
                    <input v-model="showSelectedOnly" type="checkbox" class="size-4 accent-brand" />只看已选择
                  </label>
                </div>

                <div class="max-h-[410px] min-h-[180px] flex-1 overflow-y-auto p-2">
                  <button
                    v-for="model in visibleModels"
                    :key="model.id || model.modelID"
                    type="button"
                    class="mb-1 flex min-h-12 w-full items-center gap-3 px-3 text-left transition-colors"
                    :class="model.enabled ? 'bg-brand-tint text-ink' : 'text-ink-mute hover:bg-surface-hover'"
                    @click="model.enabled = !model.enabled"
                  >
                    <span class="flex size-5 shrink-0 items-center justify-center border-[1.5px]" :class="model.enabled ? 'border-brand bg-brand' : 'border-edge-strong'">
                      <span v-if="model.enabled" class="icon-[mdi--check] text-sm text-brand-on"></span>
                    </span>
                    <span class="min-w-0 flex-1">
                      <span class="block truncate text-sm font-medium">{{ model.displayName || model.modelID }}</span>
                      <span class="block truncate font-num text-[10px] text-ink-faint">{{ model.modelID }}</span>
                    </span>
                  </button>
                  <div v-if="visibleModels.length === 0" class="flex min-h-[160px] items-center justify-center px-4 text-center text-xs leading-5 text-ink-faint">
                    {{ draft.models.length ? "没有匹配的模型" : "先拉取模型列表，或在右侧手工添加" }}
                  </div>
                </div>
              </div>

              <div class="min-h-0 min-w-0 bg-surface-base">
                <div class="border-b border-edge-soft p-3">
                  <div class="font-num text-[10px] font-bold tracking-[0.16em] text-ink-faint">手工添加</div>
                  <div class="mt-2 flex min-w-0 gap-2">
                    <input v-model="manualModelID" class="h-10 w-0 min-w-0 flex-1 border border-dashed border-edge-strong bg-surface-base px-3 font-num text-[12.5px] outline-none transition-colors focus:border-brand" placeholder="输入真实 model ID" @keydown.enter.prevent="addManualModel" />
                    <Button variant="default" class="shrink-0" @click="addManualModel">添加</Button>
                  </div>
                </div>

                <div class="max-h-[520px] overflow-y-auto p-3">
                  <div v-if="selectedModels.length === 0" class="flex min-h-[240px] flex-col items-center justify-center text-center">
                    <span class="icon-[mdi--playlist-check] text-3xl text-ink-faint"></span>
                    <div class="mt-3 text-sm font-medium text-ink-mute">尚未选择模型</div>
                    <div class="mt-1 max-w-[300px] text-xs leading-5 text-ink-faint">左侧勾选的模型会显示在这里，并最终进入 Cursor 模型列表。</div>
                  </div>

                  <div v-for="model in selectedModels" :key="model.id || model.modelID" class="mb-2 overflow-hidden border border-edge-strong bg-surface">
                    <div class="flex min-h-14 items-center gap-3 px-3">
                      <div class="min-w-0 flex-1">
                        <div class="truncate text-sm font-semibold text-ink">{{ model.displayName || model.modelID }}</div>
                        <div class="truncate font-num text-[10px] text-ink-faint">{{ model.modelID }}</div>
                      </div>
                      <button type="button" class="min-h-9 px-2 text-xs font-semibold text-brand-soft transition-colors hover:bg-brand-tint" @click="toggleAdvanced(model)">
                        {{ expandedModelID === model.modelID ? "收起" : "调参" }}
                      </button>
                      <button type="button" class="flex size-9 items-center justify-center text-ink-faint transition-colors hover:bg-danger-tint hover:text-danger-soft" title="从列表移除" @click="removeManualModel(model)">
                        <span class="icon-[mdi--close]"></span>
                      </button>
                    </div>

                    <div v-if="expandedModelID === model.modelID" class="border-t border-edge-soft bg-brand-tint p-3">
                      <div class="grid grid-cols-1 gap-3 xl:grid-cols-2">
                        <label class="flex flex-col gap-1"><span class="text-xs text-ink-mute">Cursor 显示名称</span><input v-model="model.displayName" class="h-9 border border-edge-strong bg-surface px-3 text-xs outline-none transition-colors focus:border-brand" /></label>
                        <label class="flex flex-col gap-1"><span class="text-xs text-ink-mute">悬停说明</span><input v-model="model.tooltipData" class="h-9 border border-edge-strong bg-surface px-3 text-xs outline-none transition-colors focus:border-brand" /></label>
                        <label v-if="draft.type === 'openai'" class="flex flex-col gap-1"><span class="text-xs text-ink-mute">请求端点</span><Select v-model="model.openAIEndpoint" :options="openAIEndpointOptions" /></label>
                        <label class="flex flex-col gap-1"><span class="text-xs text-ink-mute">思考强度</span><Select :model-value="draft.type === 'anthropic' ? model.anthropicThinkingEffort : model.reasoningEffort" :options="reasoningEffortOptions" @update:model-value="draft.type === 'anthropic' ? (model.anthropicThinkingEffort = $event) : (model.reasoningEffort = $event)" /></label>
                        <label class="flex flex-col gap-1"><span class="text-xs text-ink-mute">上下文窗口 Token</span><input :value="positiveIntegerValue(model, 'contextWindowTokens')" inputmode="numeric" class="h-9 border border-edge-strong bg-surface px-3 text-xs outline-none transition-colors focus:border-brand" placeholder="留空使用默认值" @input="setPositiveInteger(model, 'contextWindowTokens', $event.target.value)" /></label>
                        <label class="flex flex-col gap-1"><span class="text-xs text-ink-mute">最大输出 Token</span><input :value="positiveIntegerValue(model, draft.type === 'anthropic' ? 'anthropicMaxTokens' : 'maxCompletionTokens')" inputmode="numeric" class="h-9 border border-edge-strong bg-surface px-3 text-xs outline-none transition-colors focus:border-brand" placeholder="留空使用默认值" @input="setPositiveInteger(model, draft.type === 'anthropic' ? 'anthropicMaxTokens' : 'maxCompletionTokens', $event.target.value)" /></label>
                      </div>

                      <div class="mt-3 border border-edge p-3">
                        <label class="flex min-h-9 items-center justify-between gap-3 text-xs text-ink-mute">
                          <span>{{ draft.type === "anthropic" ? "Anthropic 额外参数 JSON" : "OpenAI 额外参数 JSON" }}</span>
                          <span class="flex items-center gap-2"><input :checked="draft.type === 'anthropic' ? model.anthropicExtraParamsEnabled : model.openAIExtraParamsEnabled" type="checkbox" class="size-4 accent-brand" @change="draft.type === 'anthropic' ? (model.anthropicExtraParamsEnabled = $event.target.checked) : (model.openAIExtraParamsEnabled = $event.target.checked)" />启用</span>
                        </label>
                        <textarea
                          v-if="draft.type === 'anthropic' ? model.anthropicExtraParamsEnabled : model.openAIExtraParamsEnabled"
                          :value="draft.type === 'anthropic' ? model.anthropicExtraParamsJSON : model.openAIExtraParamsJSON"
                          rows="4"
                          spellcheck="false"
                          class="mt-2 w-full border border-edge-strong bg-surface px-3 py-2 font-num text-xs outline-none transition-colors focus:border-brand"
                          @input="draft.type === 'anthropic' ? (model.anthropicExtraParamsJSON = $event.target.value || EXTRA_PARAMS_DEFAULT_JSON) : (model.openAIExtraParamsJSON = $event.target.value || OPENAI_EXTRA_PARAMS_DEFAULT_JSON)"
                        ></textarea>
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </section>

          <div v-if="saveError" class="border border-danger-edge bg-danger-tint px-4 py-3 text-sm text-danger-soft">{{ saveError }}</div>
          <div class="border border-edge bg-surface px-4 py-3 text-xs leading-5 text-ink-mute">
            保存后，后端会立即更新 Cursor 的 AvailableModels 响应。若 Cursor 模型选择器未自动刷新，请执行 Reload Window 或重启 Cursor。
          </div>
          <div class="flex justify-end gap-2.5">
            <Button variant="default" @click="handleCancel">取消</Button>
            <Button variant="primary" :disabled="appState.configSaving" @click="handleSave">
              {{ appState.configSaving ? "保存中..." : `保存 ${selectedModels.length} 个模型` }}
            </Button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
