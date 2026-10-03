<script setup>
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import {
  deriveTokens,
  estimateCost,
  formatCompact,
  formatPercent,
  formatUSD,
  MODEL_SEGMENT_COLORS,
  MODEL_SEGMENT_REST,
} from "@/state/usageMetrics";
import { computed, ref } from "vue";

// 模型分布：环图 + 排行表，指标可在 Token / 估算成本之间切。
// 模型归属是 usage.json schema 3 才开始记的，之前的请求进不了这张卡。
const props = defineProps({
  models: { type: Array, default: () => [] },
});

const METRIC_OPTIONS = [
  { label: "Token", value: "tokens" },
  { label: "成本", value: "cost" },
];
const MAX_SEGMENTS = 6;

const metric = ref("tokens");

const rows = computed(() => {
  const scored = props.models.map((model) => {
    const tokens = deriveTokens(model);
    return {
      model: model.model,
      provider: model.provider,
      calls: model.providerCalls,
      tokens: model.totalTokens,
      cost: estimateCost(tokens).total,
    };
  });
  const key = metric.value === "cost" ? "cost" : "tokens";
  return [...scored].sort((left, right) => right[key] - left[key]);
});

const total = computed(() => rows.value.reduce((sum, row) => sum + row[metric.value === "cost" ? "cost" : "tokens"], 0));

// 超过 6 个模型时把长尾并成「其他」，环图和排行都不至于碎成一片。
const segments = computed(() => {
  const key = metric.value === "cost" ? "cost" : "tokens";
  const head = rows.value.slice(0, MAX_SEGMENTS);
  const tail = rows.value.slice(MAX_SEGMENTS);
  const list = head.map((row, index) => ({
    key: `${row.provider}\u0000${row.model}`,
    label: row.model,
    provider: row.provider,
    calls: row.calls,
    value: row[key],
    color: MODEL_SEGMENT_COLORS[index % MODEL_SEGMENT_COLORS.length],
  }));
  if (tail.length > 0) {
    list.push({
      key: "__rest__",
      label: `其他 ${tail.length} 个`,
      provider: "",
      calls: tail.reduce((sum, row) => sum + row.calls, 0),
      value: tail.reduce((sum, row) => sum + row[key], 0),
      color: MODEL_SEGMENT_REST,
    });
  }
  return list;
});

const donutStyle = computed(() => {
  if (total.value <= 0) {
    return { background: "rgb(var(--atr-track))" };
  }
  let cursor = 0;
  const stops = segments.value.map((segment) => {
    const start = (cursor / total.value) * 100;
    cursor += segment.value;
    const end = (cursor / total.value) * 100;
    return `${segment.color} ${start}% ${end}%`;
  });
  return { background: `conic-gradient(${stops.join(", ")})` };
});

function share(value) {
  return total.value > 0 ? (value / total.value) * 100 : 0;
}

function formatValue(value) {
  return metric.value === "cost" ? formatUSD(value) : formatCompact(value);
}
</script>

<template>
  <section class="flex flex-col rounded-3xl bg-card px-[26px] pb-5 pt-5 shadow-card">
    <div class="flex flex-wrap items-center gap-3">
      <span class="text-[15px] font-semibold">模型分布</span>
      <span v-if="rows.length" class="font-num text-[13px] text-ink-3">{{ rows.length }} 个模型</span>
      <SegmentedControl v-model="metric" class="ml-auto" :options="METRIC_OPTIONS" aria-label="模型分布指标" />
    </div>

    <div v-if="rows.length === 0" class="py-10 text-center text-[13.5px] leading-[1.8] text-ink-3">
      还没有带模型归属的记录<br />
      模型维度从这一版才开始记，之前的请求只进总量与按天
    </div>

    <div v-else class="mt-5 flex flex-col gap-6 lg:flex-row lg:items-center">
      <span
        class="grid size-[132px] shrink-0 place-items-center rounded-full lg:mx-2"
        :style="donutStyle"
      >
        <span class="grid size-[92px] place-items-center rounded-full bg-card text-center">
          <span class="flex flex-col">
            <span class="font-num text-[17px] font-medium leading-tight">{{ formatValue(total) }}</span>
            <span class="text-[12px] text-ink-3">{{ metric === "cost" ? "估算" : "Token" }}</span>
          </span>
        </span>
      </span>

      <div class="flex min-w-0 flex-1 flex-col">
        <div
          v-for="segment in segments"
          :key="segment.key"
          class="flex items-center gap-3 border-t border-grid py-2.5 first:border-t-0"
        >
          <span class="size-[10px] shrink-0" :style="{ background: segment.color }"></span>
          <span class="min-w-0 flex-1">
            <span class="block truncate font-num text-[13.5px] text-ink-1">{{ segment.label }}</span>
            <span v-if="segment.provider" class="block truncate text-[12.5px] text-ink-3">{{ segment.provider }}</span>
          </span>
          <span class="hidden w-[92px] shrink-0 text-right font-num text-[13px] text-ink-3 xl:block">
            {{ segment.calls }} 次
          </span>
          <span class="h-[7px] w-[84px] shrink-0 overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full" :style="{ width: `${share(segment.value)}%`, background: segment.color }"></span>
          </span>
          <span class="w-[86px] shrink-0 text-right font-num text-[14px] font-medium">{{ formatValue(segment.value) }}</span>
          <span class="w-[52px] shrink-0 text-right font-num text-[13px] text-ink-3">{{ formatPercent(share(segment.value) / 100) }}%</span>
        </div>
      </div>
    </div>
  </section>
</template>
