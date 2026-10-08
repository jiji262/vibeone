<script setup>
// 「从预设开始」：预设下拉、地址占位符提示，以及打开厂商官方 Key 管理页的入口。
import Button from "@/components/ui/Button.vue";
import Select from "@/components/ui/Select.vue";
import { presetHasPlaceholder, PROVIDER_PRESETS } from "@/data/providerPresets";
import { toUserError } from "@/state/appState";
import { Browser } from "@wailsio/runtime";
import { computed, ref, watch } from "vue";

const props = defineProps({
  modelValue: { type: String, default: "" },
});

const emit = defineEmits(["update:modelValue"]);

const presetRegionLabels = { global: "国际", cn: "国内", relay: "中转" };
const presetOptions = computed(() =>
  PROVIDER_PRESETS.map((preset) => ({
    label: `${preset.name} · ${presetRegionLabels[preset.region]}`,
    value: preset.id,
  })),
);
const selectedPreset = computed(() => PROVIDER_PRESETS.find((item) => item.id === props.modelValue) ?? null);
const placeholderHint = computed(() =>
  presetHasPlaceholder(selectedPreset.value) ? "该预设地址含 {} 占位符，请替换为厂商分配的值再保存。" : "");
const modelListHint = computed(() =>
  selectedPreset.value?.noModelList ? "这个地址不提供模型列表，「拉取模型列表」会失败，请在下方手工添加 model ID。" : "");
const openError = ref("");

watch(() => props.modelValue, () => {
  openError.value = "";
});

async function openKeyURL() {
  openError.value = "";
  try {
    await Browser.OpenURL(selectedPreset.value.keyURL);
  } catch (error) {
    openError.value = toUserError(error);
  }
}
</script>

<template>
  <label class="flex flex-col gap-2">
    <span class="text-[14px] font-medium">从预设开始 <span class="font-normal text-ink-3">可选</span></span>
    <div class="flex items-center gap-2">
      <!-- Select 是多根组件，写在它身上的 class 会被丢掉，拉伸只能靠这层包裹。 -->
      <div class="min-w-0 flex-1">
        <Select
          :model-value="modelValue"
          :options="presetOptions"
          placeholder="选择常用厂商 / 中转站…"
          aria-label="渠道预设"
          @update:model-value="(value) => emit('update:modelValue', value)"
        />
      </div>
      <Button v-if="selectedPreset?.keyURL" class="shrink-0" variant="secondary" size="lg" @click="openKeyURL">
        <span class="icon-[mdi--open-in-new] text-[14px] text-ink-2"></span>
        去获取 API Key
      </Button>
    </div>
    <span v-if="placeholderHint" class="text-[13px] text-warn-ink">{{ placeholderHint }}</span>
    <span v-if="modelListHint" class="text-[13px] text-ink-2">{{ modelListHint }}</span>
    <span v-if="openError" class="text-[13px] text-danger-ink">{{ openError }}</span>
  </label>
</template>
