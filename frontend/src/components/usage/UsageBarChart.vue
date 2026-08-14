<script setup>
import { formatCompact } from "@/state/usageMetrics";
import { computed, ref } from "vue";

// 每日 Token 构成：手写 div 堆叠柱 + 4 档 Y 轴网格 + 悬停明细气泡。
// 数据量只有十几天，不值得为此引入图表库。
const props = defineProps({
  days: { type: Array, default: () => [] },
  height: { type: Number, default: 172 },
});

const hoveredIndex = ref(-1);

const maxTotal = computed(() => Math.max(...props.days.map((day) => day.total || 0), 1));

// Y 轴刻度取整到 1/2/5 × 10^n，读数比原始最大值好看。
const axisTop = computed(() => {
  const raw = maxTotal.value;
  const magnitude = 10 ** Math.floor(Math.log10(raw));
  const normalized = raw / magnitude;
  const step = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  return step * magnitude;
});

const axisTicks = computed(() => [1, 2 / 3, 1 / 3, 0].map((ratio) => ({
  ratio,
  label: ratio === 0 ? "0" : formatCompact(axisTop.value * ratio),
})));

const bars = computed(() =>
  props.days.map((day, index) => {
    const scale = (value) => Math.max(0, Math.round(((value || 0) / axisTop.value) * props.height));
    return {
      index,
      date: day.date,
      label: String(day.date || "").slice(5),
      turns: day.turnsTotal || 0,
      cacheRead: scale(day.cacheRead),
      input: scale(day.input),
      output: scale(day.output),
      raw: day,
    };
  }),
);
</script>

<template>
  <div class="mt-[18px] flex flex-1 gap-3.5">
    <div
      class="flex flex-col justify-between pb-6 text-right font-num text-[11.5px] text-ink-4"
      :style="{ height: `${height + 24}px` }"
    >
      <span v-for="tick in axisTicks" :key="tick.ratio">{{ tick.label }}</span>
    </div>

    <div class="relative flex-1" :style="{ height: `${height}px` }">
      <span
        v-for="tick in axisTicks"
        :key="`grid-${tick.ratio}`"
        class="absolute inset-x-0 h-px"
        :class="tick.ratio === 0 ? 'bg-axis' : 'bg-grid'"
        :style="{ top: `${(1 - tick.ratio) * 100}%` }"
      ></span>

      <div class="absolute inset-0 flex items-end gap-5 px-2">
        <span
          v-for="bar in bars"
          :key="bar.date"
          class="relative flex flex-1 flex-col items-center self-end"
          @mouseenter="hoveredIndex = bar.index"
          @mouseleave="hoveredIndex = -1"
        >
          <span
            v-if="hoveredIndex === bar.index"
            class="absolute bottom-[170px] left-1/2 z-[2] flex w-[196px] -translate-x-1/2 flex-col gap-[7px] rounded-xl bg-inverse px-4 py-3.5 shadow-pop"
          >
            <span class="flex justify-between font-num text-[12px] font-medium tracking-[0.08em] text-inverse-ink2">
              <span>{{ bar.date }}</span><span>{{ bar.turns }} 轮</span>
            </span>
            <span class="flex items-center gap-2 text-[13px] text-inverse-ink">
              <span class="size-2 rounded-[2.5px] bg-accent"></span>缓存读取
              <span class="ml-auto font-num font-medium">{{ formatCompact(bar.raw.cacheRead) }}</span>
            </span>
            <span class="flex items-center gap-2 text-[13px] text-inverse-ink">
              <span class="size-2 rounded-[2.5px] bg-chartIn"></span>输入
              <span class="ml-auto font-num font-medium">{{ formatCompact(bar.raw.input) }}</span>
            </span>
            <span class="flex items-center gap-2 text-[13px] text-inverse-ink">
              <span class="size-2 rounded-[2.5px] bg-info"></span>输出
              <span class="ml-auto font-num font-medium">{{ formatCompact(bar.raw.output) }}</span>
            </span>
            <span class="flex justify-between border-t border-inverse-line pt-[7px] text-[13px] text-inverse-ink2">
              <span>合计</span>
              <span class="font-num font-medium text-inverse-ink">{{ formatCompact(bar.raw.total) }}</span>
            </span>
          </span>
          <span
            v-if="hoveredIndex === bar.index"
            class="absolute bottom-[163px] left-1/2 z-[1] size-3 -translate-x-1/2 rotate-45 bg-inverse"
          ></span>

          <span
            class="flex w-full max-w-[52px] flex-col justify-end rounded-t-[6px] transition-shadow"
            :class="hoveredIndex === bar.index ? 'shadow-[0_0_0_2px_rgb(var(--atr-accent)/0.35)]' : ''"
          >
            <span class="rounded-t-[5px] bg-info" :style="{ height: `${bar.output}px` }"></span>
            <span class="bg-chartIn" :style="{ height: `${bar.input}px` }"></span>
            <span class="rounded-b-[2px] bg-accent" :style="{ height: `${bar.cacheRead}px` }"></span>
          </span>
          <span
            class="absolute -bottom-6 whitespace-nowrap font-num text-[12px]"
            :class="hoveredIndex === bar.index ? 'font-medium text-ink-1' : 'text-ink-3'"
          >{{ bar.label }}</span>
        </span>
      </div>
    </div>
  </div>
</template>
