<script setup>
import Sparkline from "@/components/usage/Sparkline.vue";

defineProps({
  kpis: { type: Array, required: true },
});
</script>

<template>
  <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
    <div v-for="kpi in kpis" :key="kpi.key" class="flex flex-col gap-2 rounded-2xl bg-card px-5 pb-3.5 pt-4 shadow-card">
      <div class="flex items-center text-[13px] text-ink-2">
        {{ kpi.label }}
        <span
          v-if="kpi.delta"
          class="center-row ml-auto h-5 rounded-full px-2 font-num text-[11.5px] font-medium"
          :class="kpi.delta.up ? 'bg-accent-tint text-accent-deepink' : 'bg-chip text-ink-2'"
        >{{ kpi.delta.text }}</span>
      </div>
      <div class="flex items-end gap-3">
        <span class="font-num text-[26px] font-medium leading-none tracking-[-0.02em]">
          {{ kpi.value }}<span v-if="kpi.unit" class="text-[15px] text-ink-3">{{ kpi.unit }}</span>
        </span>
        <span v-if="kpi.progress !== undefined" class="ml-auto mb-[7px] h-[7px] w-[96px] overflow-hidden rounded-full bg-track-2">
          <span class="block h-full rounded-full bg-accent" :style="{ width: `${(kpi.progress || 0) * 100}%` }"></span>
        </span>
        <Sparkline v-else class="ml-auto" :values="kpi.spark" />
      </div>
    </div>
  </div>
</template>
