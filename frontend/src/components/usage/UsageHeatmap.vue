<script setup>
import { computed, ref } from "vue";
import { heatmapBucket, heatmapGridCells } from "@/state/usageDashboard.js";
import { HEAT_LEGEND, TREND_METRICS, heatStep, heatValue } from "@/components/usage/usageChartModel.js";

const props = defineProps({
  cells: { type: Array, default: () => [] },
  buckets: { type: Array, default: () => [] },
});
const emit = defineEmits(["open-bucket"]);

const metric = ref("token");
const rows = computed(() => heatmapGridCells(props.cells));
const maximum = computed(() => Math.max(0, ...props.cells.map((cell) => heatValue(cell, metric.value))));
const hourTicks = [0, 3, 6, 9, 12, 15, 18, 21];

function tone(cell) {
  return heatStep(heatValue(cell, metric.value), maximum.value);
}

function detail(cell) {
  return `${cell?.startAt || "未知时间"} · ${heatValue(cell, metric.value)}`;
}

function open(cell) {
  if (!cell?.startAt || !cell?.endAt) return;
  emit("open-bucket", heatmapBucket(cell, props.buckets));
}
</script>

<template>
  <section class="rounded-lg border border-edge bg-surface p-4 shadow-card">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-sm font-bold text-ink">分时活跃</h2>
      <div class="inline-flex rounded-full bg-surface-side p-1">
        <button
          v-for="[key, label] in TREND_METRICS"
          :key="key"
          type="button"
          class="rounded-full px-3 py-1 font-num text-xs"
          :class="metric === key ? 'bg-ink text-surface' : 'text-ink-mute hover:bg-surface-hover'"
          @click="metric = key"
        >{{ label }}</button>
      </div>
    </div>

    <div v-if="rows.length" class="mt-4 overflow-x-auto">
      <div v-for="[day, cells] in rows" :key="day" class="grid min-w-[520px] grid-cols-[52px_repeat(24,minmax(0,1fr))] items-center gap-1">
        <span class="font-num text-[11px] text-ink-faint">{{ day }}</span>
        <button
          v-for="cell in cells"
          :key="`${cell.startAt}-${cell.hour}`"
          type="button"
          class="h-4 rounded-sm hover:ring-1 hover:ring-edge-strong"
          :class="tone(cell)"
          :style="{ gridColumn: cell.gridColumn }"
          :title="detail(cell)"
          @click="open(cell)"
        />
      </div>
      <div class="mt-2 grid min-w-[520px] grid-cols-[52px_repeat(24,minmax(0,1fr))] gap-1">
        <span />
        <span
          v-for="hour in hourTicks"
          :key="hour"
          class="font-num text-[10px] text-ink-faint"
          :style="{ gridColumn: `${hour + 2} / span 3` }"
        >{{ String(hour).padStart(2, "0") }}</span>
      </div>
      <div class="mt-3 flex items-center justify-end gap-1">
        <span class="font-num text-[10px] text-ink-faint">少</span>
        <span v-for="step in HEAT_LEGEND" :key="step" class="inline-block h-3 w-3 rounded-sm" :class="step" />
        <span class="font-num text-[10px] text-ink-faint">多</span>
      </div>
    </div>
    <div v-else class="mt-4 rounded-lg border border-dashed border-edge px-3 py-8 text-sm text-ink-mute">当前筛选没有热力图数据。</div>
  </section>
</template>
