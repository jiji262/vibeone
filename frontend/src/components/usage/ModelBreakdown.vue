<script setup>
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { DONUT_GEOMETRY, donutArcs } from "@/state/usageChartHover";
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
const active = ref(-1);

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
  return donutArcs(list);
});

function share(value) {
  return total.value > 0 ? (value / total.value) * 100 : 0;
}

function formatValue(value) {
  return metric.value === "cost" ? formatUSD(value) : formatCompact(value);
}
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex flex-wrap items-center gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="text-[15px] font-semibold">模型分布</span>
      <span v-if="rows.length" class="font-num text-[12.5px] text-ink-3">{{ rows.length }} 个模型</span>
      <SegmentedControl v-model="metric" class="ml-auto" :options="METRIC_OPTIONS" aria-label="模型分布指标" />
    </div>

    <div v-if="rows.length === 0" class="px-6 py-10 text-center text-[13.5px] leading-[1.8] text-ink-3">
      还没有带模型归属的记录<br />
      模型维度从这一版才开始记，之前的请求只进总量与按天
    </div>

    <div v-else class="flex flex-col gap-6 px-6 py-5 lg:flex-row lg:items-center" @mouseleave="active = -1">
      <div class="relative size-[132px] shrink-0 lg:mx-2">
        <svg class="size-full -rotate-90" :viewBox="`0 0 ${DONUT_GEOMETRY.box} ${DONUT_GEOMETRY.box}`" aria-hidden="true">
          <circle
            v-if="total <= 0"
            :cx="DONUT_GEOMETRY.center"
            :cy="DONUT_GEOMETRY.center"
            :r="DONUT_GEOMETRY.radius"
            fill="none"
            stroke="rgb(var(--atr-track))"
            :stroke-width="DONUT_GEOMETRY.width"
          ></circle>
          <circle
            v-for="(segment, index) in segments"
            :key="segment.key"
            :cx="DONUT_GEOMETRY.center"
            :cy="DONUT_GEOMETRY.center"
            :r="DONUT_GEOMETRY.radius"
            fill="none"
            :stroke="segment.color"
            :stroke-width="active === index ? DONUT_GEOMETRY.activeWidth : DONUT_GEOMETRY.width"
            :stroke-dasharray="segment.dashArray"
            :stroke-dashoffset="segment.dashOffset"
            class="cursor-default transition-all"
            :class="active >= 0 && active !== index ? 'opacity-25' : 'opacity-100'"
            @mouseenter="active = index"
          ></circle>
        </svg>
        <div class="pointer-events-none absolute inset-[21%] flex flex-col items-center justify-center text-center">
          <span class="max-w-[92%] truncate font-num text-[16px] font-semibold leading-tight">
            {{ active >= 0 ? formatValue(segments[active]?.value || 0) : formatValue(total) }}
          </span>
          <span class="max-w-[85%] truncate text-[11.5px] text-ink-3">
            {{ active >= 0 ? `${formatPercent(share(segments[active]?.value || 0) / 100)}%` : (metric === "cost" ? "估算" : "Token") }}
          </span>
        </div>
      </div>

      <div class="flex min-w-0 flex-1 flex-col gap-0.5">
        <div
          v-for="(segment, index) in segments"
          :key="segment.key"
          class="flex items-center gap-3 rounded-lg px-2.5 py-2.5 transition-colors"
          :class="active === index ? 'bg-well' : active >= 0 ? 'opacity-45' : 'hover:bg-well/60'"
          @mouseenter="active = index"
        >
          <span class="size-[10px] shrink-0 rounded-full" :style="{ background: segment.color }"></span>
          <span class="min-w-0 flex-1">
            <span class="block truncate font-num text-[13.5px] font-medium text-ink">{{ segment.label }}</span>
            <span v-if="segment.provider" class="block truncate text-[12px] text-ink-3">{{ segment.provider }}</span>
          </span>
          <span class="hidden w-[92px] shrink-0 text-right font-num text-[12.5px] text-ink-3 xl:block">
            {{ segment.calls }} 次
          </span>
          <span class="h-[6px] w-[84px] shrink-0 overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full" :style="{ width: `${share(segment.value)}%`, background: segment.color }"></span>
          </span>
          <span
            class="w-[86px] shrink-0 text-right font-num text-[13.5px] font-semibold"
            :class="metric === 'cost' ? 'text-cost-ink' : 'text-ink'"
          >{{ formatValue(segment.value) }}</span>
          <span class="w-[52px] shrink-0 text-right font-num text-[12.5px] text-ink-3">{{ formatPercent(share(segment.value) / 100) }}%</span>
        </div>
      </div>
    </div>
  </section>
</template>
