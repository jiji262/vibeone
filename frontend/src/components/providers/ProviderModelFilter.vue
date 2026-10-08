<script setup>
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { DISCOVERY_ALL, DISCOVERY_MISSING, DISCOVERY_NEW } from "@/state/providerDraft";
import { computed } from "vue";

// 拉取后的差异筛选：只在本次拉取结果与草稿有出入时出现，计数来自抽屉里的 diff。
const props = defineProps({
  modelValue: { type: String, default: DISCOVERY_ALL },
  diff: { type: Object, default: null },
});

const emit = defineEmits(["update:modelValue"]);

const options = computed(() => [
  { label: "全部", value: DISCOVERY_ALL },
  { label: "新发现", value: DISCOVERY_NEW, badge: props.diff?.added.size ?? 0 },
  { label: "本次未返回", value: DISCOVERY_MISSING, badge: props.diff?.missing.size ?? 0 },
]);
</script>

<template>
  <div v-if="diff" class="flex flex-wrap items-center gap-x-3 gap-y-2">
    <SegmentedControl
      :model-value="modelValue"
      :options="options"
      aria-label="按拉取结果筛选"
      @update:model-value="(value) => emit('update:modelValue', value)"
    />
    <span v-if="diff.missing.size" class="text-[12.5px] leading-[1.55] text-ink-3">
      本次未返回的模型仍保留在列表里，启用状态不变。
    </span>
  </div>
</template>
