<script setup>
import { computed, ref, watch } from "vue";
import ChartTooltip from "@/components/ui/ChartTooltip.vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
import { localHeatmapModel } from "@/state/usageLocalModel.js";

const props = defineProps({
  cells: { type: Array, default: () => [] },
  timezone: { type: String, default: "UTC" },
});

const metric = ref("token");
const model = computed(() => localHeatmapModel(props.cells, metric.value, props.timezone));

// 悬停坐标存成两个下标而非对象:十字高亮要分别判断「同一天」「同一时段」,
// 两个数比一个对象好读,也免去每次 hover 都新建对象。
const hoverDay = ref(-1);
const hoverHour = ref(-1);
const hoverAnchor = ref(null);
const hoveredCell = computed(() => {
  if (hoverDay.value < 0 || hoverHour.value < 0) return null;
  return model.value.rows[hoverDay.value]?.cells[hoverHour.value] || null;
});

function enter(day, hour, event) {
  hoverDay.value = day;
  hoverHour.value = hour;
  hoverAnchor.value = event?.currentTarget || null;
}
function leave() {
  hoverDay.value = -1;
  hoverHour.value = -1;
  hoverAnchor.value = null;
}

watch(metric, leave);

// 签名元素:Atrium accent 绿的透明度梯度,同 GitHub 贡献图语法。
// 级别→透明度写死成表,不做插值——6 级肉眼可分即可。
const LEVEL_ALPHA = [0, 0.2, 0.36, 0.54, 0.74, 0.92];

function cellStyle(level) {
  if (level <= 0) return {};
  return { background: `rgb(var(--atr-accent) / ${LEVEL_ALPHA[level]})` };
}

// 命中格放大加描边,同行同列保持原样,其余淡出——十字读出来就是「这一天」和
// 「每天的这个点」两条基线,比单格高亮信息量大。
function cellTone(day, hour) {
  if (hoverDay.value < 0) return "";
  if (day === hoverDay.value && hour === hoverHour.value) return "relative z-[2] scale-[1.45] ring-1 ring-ink shadow-pop";
  if (day === hoverDay.value || hour === hoverHour.value) return "";
  return "opacity-30";
}
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-3 border-b border-hairline bg-well/40 px-5 py-3.5">
      <span class="icon-[mdi--calendar-clock-outline] text-[17px] text-accent-ink"></span>
      <h2 class="text-[15px] font-semibold text-ink">分时活跃</h2>
      <MetricToggle v-model="metric" class="ml-auto" />
    </div>

    <div class="flex flex-col gap-[5px] px-5 pb-5 pt-4" @mouseleave="leave">
      <div v-for="(row, day) in model.rows" :key="row.label" class="flex items-center gap-[5px]">
        <span class="w-8 shrink-0 font-num text-[11px] transition-colors" :class="hoverDay === day ? 'font-semibold text-ink' : 'text-ink-3'">{{ row.label }}</span>
        <div
          v-for="cell in row.cells"
          :key="cell.hour"
          class="relative aspect-square min-w-0 flex-1 self-start"
          @mouseenter="enter(day, cell.hour, $event)"
          @mouseleave="leave"
        >
          <span
            role="img"
            :aria-label="`${cell.label} ${cell.valueText}`"
            class="block size-full rounded-[3px] transition-[transform,opacity] duration-150"
            :class="[cell.level === 0 ? 'bg-track-2' : '', cellTone(day, cell.hour)]"
            :style="cellStyle(cell.level)"
          ></span>
        </div>
      </div>
      <div class="mt-1.5 flex items-center gap-[5px]">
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
          class="size-[10px] rounded-[2px]"
          :style="cellStyle(level)"
        ></span>
        多
      </div>
    </div>

    <ChartTooltip
      :open="Boolean(hoveredCell)"
      :anchor="hoverAnchor"
      placement="top"
      :fallback-placements="['bottom', 'right', 'left']"
      :offset-px="10"
      content-class="whitespace-nowrap px-3 py-2"
    >
      <template v-if="hoveredCell">
        <p class="font-num text-[12px] font-semibold text-inverse-ink">{{ hoveredCell.label }}</p>
        <p class="mt-1 flex justify-between gap-4 font-num text-[11.5px] text-inverse-ink">
          <span class="opacity-70">{{ model.metricLabel }}:</span><span>{{ hoveredCell.valueText }}</span>
        </p>
        <p class="mt-0.5 flex justify-between gap-4 font-num text-[11.5px] text-inverse-ink">
          <span class="opacity-70">占比:</span><span>{{ hoveredCell.shareText }}</span>
        </p>
      </template>
    </ChartTooltip>
  </section>
</template>
