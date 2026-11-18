<script setup>
import Sparkline from "@/components/usage/Sparkline.vue";

defineProps({
  kpis: { type: Array, required: true },
});

// 语义分色：每张 KPI 卡按它度量的东西取色，跨页面与图表保持同一套映射。
// 顶边 2px 色条 + sparkline 同色，卡片不用彩底也能一眼分辨在看哪个维度。
const KPI_TONE = {
  calls: "accent",
  turns: "accent",
  tokens: "neutral",
  input: "info",
  output: "output",
  cacheRead: "cache",
  cost: "cost",
  hit: "cache",
};
const TOP_EDGE = {
  accent: "border-t-accent",
  info: "border-t-info",
  output: "border-t-output",
  cache: "border-t-cache",
  cost: "border-t-cost",
  neutral: "border-t-hairline-strong",
};
const PROGRESS_FILL = {
  accent: "bg-accent",
  info: "bg-info",
  output: "bg-output",
  cache: "bg-cache",
  cost: "bg-cost",
  neutral: "bg-ink-3",
};

const toneOf = (kpi) => KPI_TONE[kpi.key] || "neutral";
</script>

<template>
  <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
    <div
      v-for="kpi in kpis"
      :key="kpi.key"
      class="flex flex-col gap-2.5 rounded-xl border border-hairline border-t-[3px] bg-card px-5 pb-4 pt-4 shadow-soft"
      :class="TOP_EDGE[toneOf(kpi)]"
    >
      <div class="flex items-center text-[13px] font-medium text-ink-2">
        {{ kpi.label }}
        <span
          v-if="kpi.delta"
          class="center-row ml-auto h-5 rounded-badge px-2 font-num text-[11.5px] font-medium"
          :class="kpi.delta.up ? 'bg-accent-tint text-accent-deepink' : 'bg-chip text-ink-2'"
        >{{ kpi.delta.text }}</span>
      </div>
      <div class="flex items-end gap-3">
        <span class="font-num text-[26px] font-semibold leading-none tracking-[-0.02em]">
          {{ kpi.value }}<span v-if="kpi.unit" class="ml-0.5 text-[15px] font-medium text-ink-3">{{ kpi.unit }}</span>
        </span>
        <span v-if="kpi.progress !== undefined" class="ml-auto mb-[7px] h-[7px] w-[96px] overflow-hidden rounded-full bg-track-2">
          <span class="block h-full rounded-full" :class="PROGRESS_FILL[toneOf(kpi)]" :style="{ width: `${(kpi.progress || 0) * 100}%` }"></span>
        </span>
        <Sparkline v-else class="ml-auto" :values="kpi.spark" :tone="toneOf(kpi)" />
      </div>
    </div>
  </div>
</template>
