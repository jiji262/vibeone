<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import Drawer from "@/components/ui/Drawer.vue";
import Input from "@/components/ui/Input.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import ProviderModelRow from "@/components/providers/ProviderModelRow.vue";
import ProviderModelBatch from "@/components/providers/ProviderModelBatch.vue";
import ProviderModelFilter from "@/components/providers/ProviderModelFilter.vue";
import ProviderPresetPicker from "@/components/providers/ProviderPresetPicker.vue";
import { useModelCapabilities } from "@/composables/useModelCapabilities";
import { findPresetByBaseURL, findURLPlaceholder, presetKeyPlaceholder, PROVIDER_PRESETS } from "@/data/providerPresets";
import { getLocalAccountStatus } from "@/services/clientApi";
import {
  ANTHROPIC_IMAGE_PLACEMENT_AUTO,
  ANTHROPIC_IMAGE_PLACEMENT_PRESERVE,
  ANTHROPIC_IMAGE_PLACEMENT_RELOCATE,
  ANTHROPIC_THINKING_EFFORT_DEFAULT,
  appState,
  buildProviderCloneDraft,
  createEmptyProvider,
  createEmptyProviderModel,
  CUSTOM_HEADERS_DEFAULT_JSON,
  EXTRA_PARAMS_DEFAULT_JSON,
  discoverProviderModels,
  normalizeProvider,
  OPENAI_ENDPOINT_RESPONSES,
  OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
  PROMPT_CACHE_MODE_AUTO,
  saveProviderAt,
  toUserError,
  uniqueProviderDisplayName,
  validateProviders,
} from "@/state/appState";
import { computeDiscoveryDiff, DISCOVERY_ALL, discoveryMark, filterByDiscovery, mergeDiscoveredModels } from "@/state/providerDraft";
import { computed, onBeforeUnmount, reactive, ref, watch } from "vue";

// Provider 编辑抽屉：两步（① 连接 ② 模型），保存即刻生效，列表始终可见。
const props = defineProps({
  visible: { type: Boolean, default: false },
  index: { type: Number, default: -1 },
  defaultType: { type: String, default: "openai" },
  discoverOnOpen: { type: Boolean, default: false },
  // 复制模式：源渠道下标。草稿是它的深拷贝（不带 ID 与 Key），保存时按新增追加，不沿用 index。
  cloneFrom: { type: Number, default: -1 },
});

const emit = defineEmits(["close", "saved"]);

const providerTypes = [
  { label: "OpenAI 兼容", value: "openai" },
  { label: "Anthropic", value: "anthropic" },
];
const anthropicImagePlacementOptions = [
  { label: "自动（默认保留原位置）", value: ANTHROPIC_IMAGE_PLACEMENT_AUTO },
  { label: "保留历史图片原位置", value: ANTHROPIC_IMAGE_PLACEMENT_PRESERVE },
  { label: "搬到最后一条用户消息", value: ANTHROPIC_IMAGE_PLACEMENT_RELOCATE },
];
const draft = reactive(createEmptyProvider());
const selectedPresetId = ref("");
const searchQuery = ref("");
const manualModelID = ref("");
const expandedModelID = ref("");
const discoveryLoading = ref(false);
const discoveryError = ref("");
const discoveredEndpoint = ref("");
const saveError = ref("");
const localAccount = ref(null);
// 最近一次成功拉取与草稿的差异（{ added, missing } 或 null），只在抽屉内存里。
const discoveryDiff = ref(null);
const discoveryFilter = ref(DISCOVERY_ALL);
// 每次关闭或换草稿都会使旧请求作废，迟到结果不能并进下一次编辑。
let discoveryGeneration = 0;

const isNew = computed(() => props.index < 0);
const isClone = computed(() => props.cloneFrom >= 0);
const isLocalAccount = computed(() => draft.credentialSource === "local-codex");
const title = computed(() => {
  if (isClone.value) return "复制渠道";
  return isNew.value ? "新增渠道" : draft.displayName || "管理渠道";
});
const drawerKicker = computed(() => {
  if (isClone.value) return "复制 PROVIDER";
  return isNew.value ? "新增 PROVIDER" : "编辑 PROVIDER";
});
const selectedModels = computed(() => draft.models.filter((model) => model.enabled));
const searchedModels = computed(() => {
  const query = searchQuery.value.trim().toLowerCase();
  if (!query) return draft.models;
  return draft.models.filter((model) =>
    model.modelID.toLowerCase().includes(query) || model.displayName.toLowerCase().includes(query));
});
const visibleModels = computed(() =>
  filterByDiscovery(searchedModels.value, discoveryDiff.value, discoveryFilter.value));
const selectedPreset = computed(() => PROVIDER_PRESETS.find((item) => item.id === selectedPresetId.value) ?? null);
const apiKeyPlaceholder = computed(() => presetKeyPlaceholder(selectedPreset.value, draft.type));
const connectionVerified = computed(() => Boolean(draft.baseURL && (draft.apiKey || isLocalAccount.value)));
const baseURLPlaceholder = computed(() =>
  draft.type === "anthropic" ? "https://api.anthropic.com" : "https://api.openai.com/v1");
// 调参面板里留空 token 字段的自动值（Cursor 路径），只在抽屉打开时解析。
const { limitsFor } = useModelCapabilities(() =>
  (props.visible ? draft.models.map((model) => ({ type: draft.type, modelID: model.modelID })) : []));

watch(
  () => [props.visible, props.index, props.cloneFrom, props.discoverOnOpen],
  ([visible]) => {
    invalidateDiscovery();
    if (!visible) return;
    resetDraft();
    if (props.discoverOnOpen) handleDiscoverModels();
  },
  { immediate: true },
);

onBeforeUnmount(invalidateDiscovery);

watch(
  () => [draft.type, draft.baseURL, draft.modelsURL, draft.apiKey, draft.credentialSource,
    draft.customHeadersEnabled, draft.customHeadersJSON],
  invalidateDiscovery,
  { flush: "sync" },
);

watch(isLocalAccount, async (isLocal) => {
  if (!isLocal || localAccount.value) return;
  localAccount.value = await getLocalAccountStatus().catch(() => null);
});

// 编辑取已保存的渠道；复制取源渠道的深拷贝；都不是就是空白新渠道。
function initialDraft() {
  const source = props.index >= 0 ? appState.providers[props.index] : null;
  if (source) return normalizeProvider(source);
  const cloneSource = isClone.value ? appState.providers[props.cloneFrom] : null;
  const clone = cloneSource ? buildProviderCloneDraft(cloneSource, appState.providers) : null;
  return clone || { ...createEmptyProvider(), type: props.defaultType };
}

function resetDraft() {
  Object.assign(draft, initialDraft());
  if (!draft.type) draft.type = "openai";
  if (!draft.customHeadersJSON) draft.customHeadersJSON = CUSTOM_HEADERS_DEFAULT_JSON;
  selectedPresetId.value = findPresetByBaseURL(draft.baseURL, draft.type)?.id || "";
  searchQuery.value = "";
  manualModelID.value = "";
  expandedModelID.value = "";
  discoveryError.value = "";
  discoveredEndpoint.value = "";
  saveError.value = "";
  resetDiscoveryDiff();
}

function invalidateDiscovery() {
  discoveryGeneration += 1;
  discoveryLoading.value = false;
}

function resetDiscoveryDiff() {
  discoveryDiff.value = null;
  discoveryFilter.value = DISCOVERY_ALL;
}

function applyPreset(presetId) {
  selectedPresetId.value = presetId;
  const preset = PROVIDER_PRESETS.find((item) => item.id === presetId);
  if (!preset) return;
  if (draft.type !== preset.type) handleProviderTypeChange(preset.type);
  draft.baseURL = preset.baseURL;
  if (!draft.displayName) {
    draft.displayName = uniqueProviderDisplayName(preset.name, appState.providers.map((provider) => provider.displayName));
  }
}

function handleProviderTypeChange(type) {
  if (draft.type === type) return;
  draft.type = type;
  draft.anthropicImagePlacement = type === "anthropic"
    ? (draft.anthropicImagePlacement || ANTHROPIC_IMAGE_PLACEMENT_AUTO)
    : "";
  draft.models = draft.models.map((model) => ({
    ...createEmptyProviderModel(model.modelID, model.displayName),
    ...model,
    reasoningEffort: type === "openai" ? (model.reasoningEffort || "medium") : "",
    openAIEndpoint: type === "openai" ? (model.openAIEndpoint || OPENAI_ENDPOINT_RESPONSES) : "",
    promptCacheMode: type === "openai" ? (model.promptCacheMode || PROMPT_CACHE_MODE_AUTO) : "",
    openAIExtraParamsEnabled: type === "openai" ? Boolean(model.openAIExtraParamsEnabled) : false,
    openAIExtraParamsJSON: type === "openai" ? (model.openAIExtraParamsJSON || OPENAI_EXTRA_PARAMS_DEFAULT_JSON) : "",
    anthropicExtraParamsEnabled: type === "anthropic" ? Boolean(model.anthropicExtraParamsEnabled) : false,
    anthropicExtraParamsJSON: type === "anthropic" ? (model.anthropicExtraParamsJSON || EXTRA_PARAMS_DEFAULT_JSON) : "",
    anthropicThinkingEffort: type === "anthropic"
      ? (model.anthropicThinkingEffort || ANTHROPIC_THINKING_EFFORT_DEFAULT)
      : "",
    maxCompletionTokens: type === "openai" ? Number(model.maxCompletionTokens || 0) : 0,
    anthropicMaxTokens: type === "anthropic" ? Number(model.anthropicMaxTokens || 0) : 0,
    thinkingBudgetTokens: type === "anthropic" ? Number(model.thinkingBudgetTokens || 0) : 0,
  }));
  discoveryError.value = "";
  discoveredEndpoint.value = "";
  resetDiscoveryDiff();
}

async function handleDiscoverModels() {
  if (!props.visible || discoveryLoading.value) return;
  const generation = ++discoveryGeneration;
  const isCurrent = () => props.visible && generation === discoveryGeneration;
  discoveryError.value = "";
  saveError.value = "";
  resetDiscoveryDiff();
  discoveryLoading.value = true;
  try {
    const result = await discoverProviderModels(draft);
    if (!isCurrent()) return;
    const options = Array.isArray(result?.models) ? result.models : [];
    const diff = computeDiscoveryDiff(draft.models, options);
    draft.models = mergeDiscoveredModels(draft.models, options, createEmptyProviderModel);
    discoveryDiff.value = diff;
    discoveredEndpoint.value = String(result?.endpoint || "");
    if (options.length === 0) {
      discoveryError.value = "接口返回成功，但没有发现可用模型；可以手工添加模型标识。";
    }
  } catch (error) {
    if (isCurrent()) discoveryError.value = toUserError(error);
  } finally {
    if (isCurrent()) discoveryLoading.value = false;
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
  discoveryFilter.value = DISCOVERY_ALL;
}

function toggleModel(model) {
  model.enabled = !model.enabled;
  if (!model.enabled && expandedModelID.value === model.modelID) expandedModelID.value = "";
}

// 批量停用后，展开中的调参面板若属于已停用模型就收起，与逐个停用一致。
function collapseDisabledExpand() {
  const expanded = draft.models.find((model) => model.modelID === expandedModelID.value);
  if (expanded && !expanded.enabled) expandedModelID.value = "";
}

function toggleExpand(model) {
  expandedModelID.value = expandedModelID.value === model.modelID ? "" : model.modelID;
}

async function handleSave() {
  Object.assign(draft, normalizeProvider(draft));
  const validationError = validateProviders([draft]);
  if (validationError) {
    saveError.value = validationError;
    return;
  }
  // 后端只拒绝 host 里的花括号，path 里的占位符会被原样打到上游，只能在这里拦。
  const placeholder = findURLPlaceholder(draft.baseURL);
  if (placeholder) {
    saveError.value = `Base URL 里的 ${placeholder} 是占位符，请换成厂商分配的值再保存。`;
    return;
  }
  // 复制模式提前做跨渠道校验（与写盘时同一套规则），并且永远按新增追加，不会覆盖源渠道。
  const conflict = isClone.value ? validateProviders([...appState.providers, draft]) : "";
  if (conflict) {
    saveError.value = `复制出的渠道与已有渠道冲突：${conflict}`;
    return;
  }
  const result = await saveProviderAt(isClone.value ? -1 : props.index, draft);
  if (!result.ok) {
    saveError.value = result.error;
    return;
  }
  saveError.value = "";
  emit("saved", result.index);
  emit("close");
}
</script>

<template>
  <Drawer
    :visible="visible"
    :kicker="drawerKicker"
    :title="title"
    @close="emit('close')"
  >
    <template #status>
      <Badge :tone="selectedModels.length ? 'accent' : 'neutral'" size="sm">
        {{ selectedModels.length ? "已选模型" : "尚未选模型" }}
      </Badge>
      <span class="font-num text-[13px] text-ink-3">{{ selectedModels.length }} / {{ draft.models.length }} 已启用</span>
    </template>

    <div class="flex flex-col gap-6">
      <!-- ① 连接 -->
      <section class="flex flex-col gap-3.5">
        <div class="flex items-center gap-2.5 border-b border-hairline pb-2.5">
          <span class="grid size-6 place-items-center rounded-md bg-accent font-num text-[11px] font-semibold text-accent-on">01</span>
          <span class="text-[15px] font-semibold">连接</span>
          <span class="ml-auto font-num text-[12px] font-medium" :class="connectionVerified ? 'text-accent-ink' : 'text-ink-3'">
            {{ connectionVerified ? "已填写" : "待填写" }}
          </span>
        </div>

        <ProviderPresetPicker
          v-if="isNew"
          :model-value="selectedPresetId"
          @update:model-value="applyPreset"
        />

        <SegmentedControl
          :model-value="draft.type"
          :options="providerTypes"
          :disabled="isLocalAccount"
          aria-label="Provider 类型"
          class="w-full [&>button]:flex-1"
          @update:model-value="handleProviderTypeChange"
        />

        <label class="flex flex-col gap-2">
          <span class="text-[13.5px] font-medium text-ink">显示名称</span>
          <Input v-model="draft.displayName" placeholder="例如：OpenAI 官方" />
        </label>

        <div v-if="isLocalAccount" class="flex flex-col gap-1.5 rounded-xl border border-hairline bg-well px-4 py-3.5">
          <div class="center-row gap-2 text-[14px] font-semibold">
            本机 Codex 账号（只读）
            <Badge v-if="localAccount" :tone="localAccount?.codex?.status === 'ok' ? 'accent' : 'danger'" size="sm">
              {{ localAccount?.codex?.status === "ok" ? "健康" : "失效" }}
            </Badge>
          </div>
          <div class="text-[13px] leading-[1.6] text-ink-2">
            凭据由本机 Codex 登录提供，无需填写 API Key 与 Base URL。该渠道不支持采样参数。
          </div>
        </div>

        <template v-else>
          <label class="flex flex-col gap-2">
            <span class="text-[13.5px] font-medium text-ink">Base URL</span>
            <Input v-model="draft.baseURL" mono :placeholder="baseURLPlaceholder" />
          </label>
          <label class="flex flex-col gap-2">
            <span class="text-[13.5px] font-medium text-ink">API Key</span>
            <Input v-model="draft.apiKey" type="password" allow-visibility-toggle autocomplete="off" :placeholder="apiKeyPlaceholder" />
            <span v-if="isClone" class="text-[12.5px] leading-[1.55] text-ink-3">
              复制不会带上原渠道的 API Key，请填写新的 Key；模型显示名已加后缀，避免与原渠道重名。
            </span>
          </label>
        </template>

        <label v-if="!isLocalAccount" class="flex flex-col gap-2">
          <span class="text-[13.5px] font-medium text-ink">模型列表地址 <span class="font-normal text-ink-3">可选</span></span>
          <Input v-model="draft.modelsURL" mono placeholder="留空自动使用 /v1/models" />
        </label>

        <label v-if="draft.type === 'anthropic'" class="flex flex-col gap-2">
          <span class="text-[13.5px] font-medium text-ink">历史图片位置</span>
          <Select v-model="draft.anthropicImagePlacement" :options="anthropicImagePlacementOptions" />
          <span class="text-[12.5px] leading-[1.55] text-ink-3">
            自动模式优先保持消息前缀稳定；仅在兼容端点确实丢失历史图片时选择搬移。
          </span>
        </label>

        <div class="flex items-center gap-2.5 text-[13.5px] text-ink-2">
          <Switch
            bare
            compact
            label="自定义请求头"
            :enabled="Boolean(draft.customHeadersEnabled)"
            @change="(value) => (draft.customHeadersEnabled = value)"
          />
          自定义请求头
        </div>
        <textarea
          v-if="draft.customHeadersEnabled"
          v-model="draft.customHeadersJSON"
          rows="4"
          spellcheck="false"
          class="w-full resize-y rounded-md border border-hairline bg-field px-3 py-2 font-num text-[12.5px] leading-[1.6] outline-none transition-colors focus:border-accent focus:bg-card focus:shadow-ring"
        ></textarea>
      </section>

      <!-- ② 模型 -->
      <section class="flex flex-col gap-3">
        <div class="flex items-center gap-2.5 border-b border-hairline pb-2.5">
          <span class="grid size-6 place-items-center rounded-md bg-accent font-num text-[11px] font-semibold text-accent-on">02</span>
          <span class="text-[15px] font-semibold">模型</span>
          <Button class="ml-auto" variant="secondary" size="sm" :disabled="discoveryLoading" @click="handleDiscoverModels">
            <span class="icon-[mdi--refresh] text-[14px]" :class="{ 'atr-spin': discoveryLoading }"></span>
            {{ discoveryLoading ? "拉取中..." : draft.models.length ? "刷新列表" : "拉取模型列表" }}
          </Button>
        </div>

        <div v-if="discoveredEndpoint" class="truncate rounded-lg border border-accent/30 bg-accent-tint px-3 py-2 font-num text-[12px] text-accent-ink" :title="discoveredEndpoint">
          {{ discoveredEndpoint }}
        </div>
        <div v-if="discoveryError" class="rounded-lg border border-danger-edge bg-danger-surface px-3.5 py-2.5 text-[13px] leading-[1.6] text-danger-ink">
          {{ discoveryError }}
        </div>

        <div class="center-row h-9 gap-2.5 rounded-md border border-hairline bg-field px-3.5 text-[14px] transition-colors focus-within:border-accent focus-within:bg-card focus-within:shadow-ring">
          <span class="icon-[mdi--magnify] shrink-0 text-[15px] text-ink-3"></span>
          <input
            v-model="searchQuery"
            class="min-w-0 flex-1 bg-transparent outline-none placeholder:text-ink-3"
            :placeholder="`搜索 ${draft.models.length} 个模型`"
          />
        </div>
        <ProviderModelFilter v-model="discoveryFilter" :diff="discoveryDiff" />
        <ProviderModelBatch
          :models="visibleModels"
          :provider-id="draft.id"
          :enabled-count="selectedModels.length"
          @disabled="collapseDisabledExpand"
        />

        <div class="flex flex-col gap-1">
          <ProviderModelRow
            v-for="model in visibleModels"
            :key="model.id || model.modelID"
            :model="model"
            :provider-type="draft.type"
            :expanded="expandedModelID === model.modelID"
            :mark="discoveryMark(discoveryDiff, model.modelID)"
            :auto-limits="limitsFor(draft.type, model.modelID)"
            @toggle="toggleModel(model)"
            @expand="toggleExpand(model)"
          />
          <div v-if="visibleModels.length === 0" class="rounded-xl border border-dashed border-dash bg-well px-4 py-8 text-center text-[13.5px] leading-[1.7] text-ink-3">
            {{ draft.models.length ? "没有匹配的模型" : "先拉取模型列表，或在下面手工添加 model ID" }}
          </div>
        </div>

        <div class="flex gap-2">
          <input
            v-model="manualModelID"
            class="h-9 min-w-0 flex-1 rounded-md border border-hairline bg-field px-3.5 font-num text-[13.5px] outline-none transition-colors placeholder:text-ink-3 focus:border-accent focus:bg-card focus:shadow-ring"
            placeholder="手工添加：输入真实 model ID"
            @keydown.enter.prevent="addManualModel"
          />
          <Button variant="secondary" size="sm" @click="addManualModel">添加</Button>
        </div>

        <div v-if="saveError" class="rounded-lg border border-danger-edge bg-danger-surface px-3.5 py-2.5 text-[13px] leading-[1.6] text-danger-ink">
          {{ saveError }}
        </div>
      </section>
    </div>

    <template #footer>
      <span class="text-[13.5px] text-ink-2">保存即刻生效</span>
      <Button class="ml-auto" variant="ghost" size="lg" @click="emit('close')">取消</Button>
      <Button variant="primary" size="lg" :disabled="appState.configSaving || discoveryLoading" @click="handleSave">
        {{ appState.configSaving ? "保存中..." : `保存 ${selectedModels.length} 个模型` }}
      </Button>
    </template>
  </Drawer>
</template>
