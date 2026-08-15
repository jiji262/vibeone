<script setup>
import { computed, ref } from "vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
import { localHeatmapModel } from "@/state/usageLocalModel.js";

const props = defineProps({
  cells: { type: Array, default: () => [] },
  timezone: { type: String, default: "UTC" },
});

const metric = ref("token");
const model = computed(() => localHeatmapModel(props.cells, metric.value, props.timezone));

// 签名元素:Atrium accent 绿的透明度梯度,同 GitHub 贡献图语法。
// 级别→透明度写死成表,不做插值——6 级肉眼可分即可。
const LEVEL_ALPHA = [0, 0.14, 0.3, 0.48, 0.68, 0.9];

function cellStyle(level) {
  if (level <= 0) return {};
  return { background: `rgb(var(--atr-accent) / ${LEVEL_ALPHA[level]})` };
}
</script>

<template>
  <section class="flex flex-col rounded-3xl bg-card px-[26px] pb-[18px] pt-5 shadow-card">
    <div class="flex items-center gap-3">
      <span class="icon-[mdi--calendar-clock-outline] text-[17px] text-ink-2"></span>
      <h2 class="text-[15px] font-medium text-ink">分时活跃</h2>
      <MetricToggle v-model="metric" class="ml-auto" />
    </div>

    <div class="mt-4 flex flex-col gap-[5px]">
      <div v-for="row in model.rows" :key="row.label" class="flex items-center gap-[5px]">
        <span class="w-8 shrink-0 font-num text-[11px] text-ink-3">{{ row.label }}</span>
        <span
          v-for="cell in row.cells"
          :key="cell.hour"
          class="aspect-square min-w-0 flex-1 self-start rounded-[3px]"
          :class="cell.level === 0 ? 'bg-track-2' : ''"
          :style="cellStyle(cell.level)"
          :title="cell.title"
        ></span>
      </div>
      <div class="mt-1 flex items-center gap-[5px]">
        <span class="w-8 shrink-0"></span>
        <div class="flex min-w-0 flex-1 justify-between font-num text-[11px] text-ink-3">
          <span>00</span><span>03</span><span>06</span><span>09</span><span>12</span><span>15</span><span>18</span><span>21</span>
        </div>
      </div>
      <div class="mt-1 flex items-center justify-end gap-1.5 font-num text-[11px] text-ink-3">
        少
        <span
          v-for="level in [1, 2, 3, 4, 5]"
          :key="level"
          class="size-[10px] rounded-[3px]"
          :style="cellStyle(level)"
        ></span>
        多
      </div>
    </div>
  </section>
</template>
