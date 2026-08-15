<script setup>
import { computed, ref } from "vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
import { formatMetric, localTrendModel } from "@/state/usageLocalModel.js";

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
</script>

<template>
  <section class="flex flex-col rounded-3xl bg-card px-[26px] pb-[18px] pt-5 shadow-card">
    <div class="flex flex-wrap items-center gap-3">
      <span class="icon-[mdi--chart-timeline-variant] text-[17px] text-ink-2"></span>
      <h2 class="text-[15px] font-medium text-ink">{{ model.title }}</h2>
      <div v-if="metric === 'token'" class="ml-auto flex items-center gap-3 text-[12px] text-ink-2">
        <span class="center-row gap-1.5"><span class="size-2 rounded-[2.5px] bg-info"></span>输出</span>
        <span class="center-row gap-1.5"><span class="size-2 rounded-[2.5px] bg-chartIn"></span>输入</span>
        <span class="center-row gap-1.5"><span class="size-2 rounded-[2.5px] bg-accent"></span>缓存</span>
      </div>
      <MetricToggle v-model="metric" :class="metric === 'token' ? '' : 'ml-auto'" />
    </div>

    <div v-if="model.bars.length" class="mt-4">
      <div class="flex h-[190px] items-end gap-[3px]">
        <div
          v-for="(bar, index) in model.bars"
          :key="index"
          class="group relative flex h-full min-w-0 flex-1 flex-col items-stretch justify-end"
          @mouseenter="hovered = index"
          @mouseleave="hovered = -1"
        >
          <div
            v-if="hovered === index"
            class="absolute bottom-full z-[2] mb-2 whitespace-nowrap rounded-xl bg-inverse px-3.5 py-2.5 shadow-pop"
            :class="index < model.bars.length / 2 ? 'left-0' : 'right-0'"
          >
            <p class="font-num text-[12.5px] font-semibold text-card">{{ bar.label }}</p>
            <p v-for="row in bar.detail" :key="row.label" class="mt-1 flex justify-between gap-4 font-num text-[11.5px]" :class="row.tone === 'cost' ? 'text-accent' : 'text-card'">
              <span class="opacity-70" :class="row.tone === 'cost' ? 'opacity-100' : ''">{{ row.label }}:</span>
              <span>{{ row.value }}</span>
            </p>
          </div>
          <span
            v-for="segment in bar.segments"
            :key="segment.name"
            class="block w-full first:rounded-t-[5px] last:rounded-b-[2px]"
            :class="[segment.cls, hovered === index ? 'opacity-100' : 'opacity-90']"
            :style="{ height: barHeight(segment.value) }"
          ></span>
        </div>
      </div>
      <div class="mt-2 flex justify-between font-num text-[11px] text-ink-3">
        <span>{{ model.bars[0]?.label }}</span>
        <span v-if="model.bars.length > 2">{{ model.bars[Math.floor(model.bars.length / 2)]?.label }}</span>
        <span>{{ model.bars.at(-1)?.label }}</span>
      </div>
    </div>
    <p v-else class="mt-6 pb-4 text-[13px] text-ink-3">所选范围内没有用量。调宽时间范围,或点「立即扫描」采集本地历史。</p>
  </section>
</template>
