<script setup>
import { LOCAL_METRICS } from "@/state/usageLocalModel.js";

defineProps({
  modelValue: { type: String, default: "token" },
  metrics: { type: Array, default: () => LOCAL_METRICS },
});
defineEmits(["update:modelValue"]);
</script>

<template>
  <div class="flex items-center gap-0.5 rounded-full bg-chip p-0.5">
    <button
      v-for="[key, label] in metrics"
      :key="key"
      type="button"
      class="rounded-full px-3 py-1 font-num text-[12px] transition-colors"
      :class="modelValue === key ? 'bg-ink text-card' : 'text-ink-2 hover:text-ink'"
      @click="$emit('update:modelValue', key)"
    >{{ label }}</button>
  </div>
</template>
