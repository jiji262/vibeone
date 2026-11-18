<script setup>
import { LOCAL_METRICS } from "@/state/usageLocalModel.js";

defineProps({
  modelValue: { type: String, default: "token" },
  metrics: { type: Array, default: () => LOCAL_METRICS },
});
defineEmits(["update:modelValue"]);
</script>

<template>
  <div class="inline-flex items-center gap-[2px] rounded-lg border border-hairline bg-well p-[3px]">
    <button
      v-for="[key, label] in metrics"
      :key="key"
      type="button"
      class="h-[24px] rounded-sm border px-2.5 font-num text-[11.5px] transition-all focus-visible:shadow-ring"
      :class="modelValue === key
        ? 'border-hairline bg-card font-semibold text-ink shadow-soft'
        : 'border-transparent font-medium text-ink-2 hover:text-ink'"
      @click="$emit('update:modelValue', key)"
    >{{ label }}</button>
  </div>
</template>
