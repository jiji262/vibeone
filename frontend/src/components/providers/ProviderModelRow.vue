<script setup>
import Badge from "@/components/ui/Badge.vue";
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import {
  EXTRA_PARAMS_DEFAULT_JSON,
  OPENAI_ENDPOINT_CHAT_COMPLETIONS,
  OPENAI_ENDPOINT_CUSTOM,
  OPENAI_ENDPOINT_RESPONSES,
  OPENAI_EXTRA_PARAMS_DEFAULT_JSON,
  PROMPT_CACHE_MODE_AUTO,
  PROMPT_CACHE_MODE_HYBRID,
  PROMPT_CACHE_MODE_IMPLICIT,
  PROMPT_CACHE_MODE_OFF,
} from "@/state/appState";
import { autoLimitsHint, autoTokenPlaceholder } from "@/state/modelCapabilities";
import { computed } from "vue";

// 抽屉里的单个模型行：勾选 + 行内「调参 ⌄」展开。
// model 是 draft 里的响应式对象，直接就地改，保持与 Provider 草稿同一份状态。
const props = defineProps({
  model: { type: Object, required: true },
  providerType: { type: String, default: "openai" },
  expanded: { type: Boolean, default: false },
  // 拉取后的差异标记：new / missing，空串不显示（见 state/providerDraft.js）。
  mark: { type: String, default: "" },
  // 留空时 Cursor 路径的自动值与来源（ResolveModelCapabilities 的一条结果）；没有就保持「默认」。
  autoLimits: { type: Object, default: null },
});

const emit = defineEmits(["toggle", "expand"]);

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

const promptCacheModeOptions = [
  { label: "自动判断", value: PROMPT_CACHE_MODE_AUTO },
  { label: "关闭", value: PROMPT_CACHE_MODE_OFF },
  { label: "仅隐式缓存", value: PROMPT_CACHE_MODE_IMPLICIT },
  { label: "隐式 + 稳定前缀断点", value: PROMPT_CACHE_MODE_HYBRID },
];

const isAnthropic = computed(() => props.providerType === "anthropic");
const maxTokensKey = computed(() => (isAnthropic.value ? "anthropicMaxTokens" : "maxCompletionTokens"));
const extraParamsEnabled = computed(() =>
  isAnthropic.value ? props.model.anthropicExtraParamsEnabled : props.model.openAIExtraParamsEnabled,
);
const extraParamsJSON = computed(() =>
  isAnthropic.value ? props.model.anthropicExtraParamsJSON : props.model.openAIExtraParamsJSON,
);
const contextPlaceholder = computed(() => autoTokenPlaceholder(props.autoLimits, "context"));
const maxOutputPlaceholder = computed(() => autoTokenPlaceholder(props.autoLimits, "maxOutput"));
const limitsHint = computed(() => autoLimitsHint(props.autoLimits));
const thinkingEffort = computed(() =>
  isAnthropic.value ? props.model.anthropicThinkingEffort : props.model.reasoningEffort,
);

function setThinkingEffort(value) {
  if (isAnthropic.value) {
    props.model.anthropicThinkingEffort = value;
  } else {
    props.model.reasoningEffort = value;
  }
}

function setExtraParamsEnabled(enabled) {
  if (isAnthropic.value) {
    props.model.anthropicExtraParamsEnabled = enabled;
  } else {
    props.model.openAIExtraParamsEnabled = enabled;
  }
}

function setExtraParamsJSON(value) {
  if (isAnthropic.value) {
    props.model.anthropicExtraParamsJSON = value || EXTRA_PARAMS_DEFAULT_JSON;
  } else {
    props.model.openAIExtraParamsJSON = value || OPENAI_EXTRA_PARAMS_DEFAULT_JSON;
  }
}

function positiveIntegerValue(key) {
  return props.model[key] > 0 ? String(props.model[key]) : "";
}

function setPositiveInteger(key, value) {
  const text = String(value || "").trim();
  props.model[key] = /^\d+$/.test(text) && Number(text) > 0 ? Number(text) : 0;
}
</script>

<template>
  <div>
    <div
      class="flex h-[46px] items-center gap-3 rounded-md px-3 transition-colors"
      :class="model.enabled ? 'bg-accent-sel' : 'hover:bg-well'"
    >
      <button
        type="button"
        class="grid size-5 shrink-0 place-items-center rounded-sm border-[1.5px] transition-colors"
        :class="model.enabled ? 'border-accent bg-accent text-accent-on' : 'border-dash bg-field'"
        :aria-pressed="model.enabled"
        :aria-label="model.enabled ? '取消启用' : '启用'"
        @click="emit('toggle')"
      >
        <span v-if="model.enabled" class="icon-[mdi--check] text-[13px]"></span>
      </button>
      <button type="button" class="min-w-0 flex-1 truncate text-left text-[14.5px]" :class="model.enabled ? 'font-semibold' : 'font-medium text-ink-nav'" @click="emit('toggle')">
        {{ model.displayName || model.modelID }}
      </button>
      <Badge v-if="mark" :tone="mark === 'missing' ? 'warn' : 'neutral'" :dot="false" size="sm">
        {{ mark === "missing" ? "本次未返回" : "新" }}
      </Badge>
      <span class="shrink-0 truncate font-num text-[12.5px] text-ink-3" :title="model.modelID">{{ model.modelID }}</span>
      <button
        v-if="model.enabled"
        type="button"
        class="shrink-0 text-[13.5px] font-semibold transition-colors"
        :class="expanded ? 'text-accent-ink' : 'text-ink-2 hover:text-accent-ink'"
        @click="emit('expand')"
      >
        调参 <span class="icon-[mdi--chevron-down] align-middle text-[14px] transition-transform" :class="{ 'rotate-180': expanded }"></span>
      </button>
    </div>

    <div v-if="expanded && model.enabled" class="mt-1 flex flex-col gap-3 rounded-md bg-well px-3.5 pb-4 pt-3.5">
      <div class="grid grid-cols-2 gap-3">
        <label class="flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">Grok Build 显示名称</span>
          <input
            v-model="model.displayName"
            class="h-[34px] rounded-sm bg-card px-3 text-[14px] outline-none transition focus:shadow-ring"
          />
        </label>
        <label class="flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">思考强度</span>
          <Select :model-value="thinkingEffort" :options="reasoningEffortOptions" @update:model-value="setThinkingEffort" />
        </label>
        <label v-if="!isAnthropic" class="col-span-2 flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">请求端点</span>
          <Select v-model="model.openAIEndpoint" :options="openAIEndpointOptions" />
        </label>
        <label v-if="!isAnthropic" class="col-span-2 flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">Prompt Cache</span>
          <Select v-model="model.promptCacheMode" :options="promptCacheModeOptions" />
          <span class="text-[12px] leading-[1.5] text-ink-3">
            自动模式只在已确认支持的 Responses 模型和端点启用稳定前缀断点。
          </span>
        </label>
        <label class="flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">上下文窗口</span>
          <input
            :value="positiveIntegerValue('contextWindowTokens')"
            inputmode="numeric"
            :placeholder="contextPlaceholder"
            class="h-[34px] rounded-sm bg-card px-3 font-num text-[13.5px] outline-none transition placeholder:text-ink-3 focus:shadow-ring"
            @input="setPositiveInteger('contextWindowTokens', $event.target.value)"
          />
        </label>
        <label class="flex flex-col gap-1.5">
          <span class="text-[13px] text-ink-2">最大输出</span>
          <input
            :value="positiveIntegerValue(maxTokensKey)"
            inputmode="numeric"
            :placeholder="maxOutputPlaceholder"
            class="h-[34px] rounded-sm bg-card px-3 font-num text-[13.5px] outline-none transition placeholder:text-ink-3 focus:shadow-ring"
            @input="setPositiveInteger(maxTokensKey, $event.target.value)"
          />
        </label>
        <p v-if="limitsHint" class="col-span-2 flex flex-col gap-0.5 text-[12px] leading-[1.5] text-ink-3">
          <span>{{ limitsHint }}</span>
          <span>自动值只用于 Grok Build；Claude Code、Codex 经本机中继时不按它封顶。</span>
        </p>
      </div>

      <div class="flex items-center gap-2.5 text-[13.5px] text-ink-2">
        <Switch bare compact label="额外参数 JSON" :enabled="Boolean(extraParamsEnabled)" @change="setExtraParamsEnabled" />
        额外参数 JSON
      </div>
      <textarea
        v-if="extraParamsEnabled"
        :value="extraParamsJSON"
        rows="4"
        spellcheck="false"
        class="w-full resize-y rounded-sm bg-card px-3 py-2 font-num text-[12.5px] leading-[1.6] outline-none transition focus:shadow-ring"
        @input="setExtraParamsJSON($event.target.value)"
      ></textarea>
    </div>
  </div>
</template>
