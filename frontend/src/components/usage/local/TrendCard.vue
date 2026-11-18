<script setup>
import { computed, ref } from "vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
import { tipSideClass } from "@/state/usageChartHover.js";
import { localTrendModel } from "@/state/usageLocalModel.js";

const props = defineProps({
  buckets: { type: Array, default: () => [] },
  timezone: { type: String, default: "UTC" },
});

const metric = ref("token");
const model = computed(() => localTrendModel(props.buckets, metric.value, props.timezone));
const hovered = ref(-1);

function barHeight(value) {
  return `${Math.max(value > 0 ? 2 : 0, Math.round((value / model.value.max) * 168))}px`;
}

// 明细只活在浮层里,读屏取不到;把同一份数字拼成 aria-label 兜底。
function barAria(bar) {
  return [bar.label, ...bar.detail.map((row) => `${row.label} ${row.value}`)].join(" · ");
}
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex flex-wrap items-center gap-3 border-b border-hairline bg-well/55 px-5 py-3.5">
      <span class="icon-[mdi--chart-timeline-variant] text-[17px] text-accent-ink"></span>
      <h2 class="text-[15px] font-semibold text-ink">{{ model.title }}</h2>
      <div v-if="metric === 'token'" class="ml-auto flex items-center gap-3 text-[12px] text-ink-2">
        <span class="center-row gap-1.5"><span class="size-2 rounded-full bg-chartOut"></span>输出</span>
        <span class="center-row gap-1.5"><span class="size-2 rounded-full bg-chartIn"></span>输入</span>
        <span class="center-row gap-1.5"><span class="size-2 rounded-full bg-chartCache"></span>缓存</span>
      </div>
      <MetricToggle v-model="metric" :class="metric === 'token' ? '' : 'ml-auto'" />
    </div>

    <div v-if="model.bars.length" class="px-5 pb-5 pt-4">
      <div class="flex h-[190px] items-end gap-[3px] border-b border-hairline pb-px">
        <div
          v-for="(bar, index) in model.bars"
          :key="index"
          role="img"
          :aria-label="barAria(bar)"
          class="group relative flex h-full min-w-0 flex-1 flex-col items-stretch justify-end transition-opacity"
          :class="hovered >= 0 && hovered !== index ? 'opacity-30' : ''"
          @mouseenter="hovered = index"
          @mouseleave="hovered = -1"
        >
          <span v-if="hovered === index" class="pointer-events-none absolute -inset-x-px inset-y-0 rounded-t bg-track-2/70"></span>
          <div
            v-if="hovered === index"
            class="pointer-events-none absolute bottom-full z-[2] mb-2 whitespace-nowrap rounded-xl bg-inverse px-3.5 py-2.5 shadow-pop"
            :class="tipSideClass(index, model.bars.length)"
          >
            <p class="font-num text-[12.5px] font-semibold text-inverse-ink">{{ bar.label }}</p>
            <p v-for="row in bar.detail" :key="row.label" class="mt-1 flex justify-between gap-4 font-num text-[11.5px]" :class="row.tone === 'cost' ? 'text-cost [[data-theme=night]_&]:text-cost-tint' : 'text-inverse-ink'">
              <span class="opacity-70" :class="row.tone === 'cost' ? 'opacity-100' : ''">{{ row.label }}:</span>
              <span>{{ row.value }}</span>
            </p>
          </div>
          <span
            v-for="(segment, segIdx) in bar.segments"
            :key="segment.name"
            class="relative block w-full"
            :class="[segment.cls, segIdx === 0 ? 'rounded-t-[3px]' : '', hovered === index ? 'opacity-100' : 'opacity-90']"
            :style="{ height: barHeight(segment.value) }"
          ></span>
        </div>
      </div>
      <div class="mt-2.5 flex justify-between font-num text-[11px] text-ink-3">
        <span>{{ model.bars[0]?.label }}</span>
        <span v-if="model.bars.length > 2">{{ model.bars[Math.floor(model.bars.length / 2)]?.label }}</span>
        <span>{{ model.bars.at(-1)?.label }}</span>
      </div>
    </div>
    <p v-else class="px-5 py-9 text-[13.5px] text-ink-2">所选范围内没有用量。调宽时间范围,或点「立即扫描」采集本机历史。</p>
  </section>
</template>
