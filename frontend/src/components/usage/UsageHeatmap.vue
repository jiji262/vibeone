<script setup>
import { computed } from "vue";
import { heatmapBucket, heatmapGridCells } from "@/state/usageDashboard.js";

const props = defineProps({
  cells: { type: Array, default: () => [] },
  buckets: { type: Array, default: () => [] },
});
const emit = defineEmits(["open-bucket"]);

function count(cell) {
  const kpis = cell?.kpis || {};
  return Number(kpis.requests ?? kpis.sessions ?? kpis.attempts ?? 0) || 0;
}

const maximum = computed(() => Math.max(1, ...props.cells.map(count)));
const rows = computed(() => heatmapGridCells(props.cells));

function tone(cell) {
  const ratio = count(cell) / maximum.value;
  if (ratio > 0.75) return "bg-brand text-brand-on";
  if (ratio > 0.45) return "bg-brand-edge text-ink";
  if (ratio > 0) return "bg-brand-tint text-ink";
  return "bg-surface-side text-ink-faint";
}

function detail(cell) {
  const repeat = cell?.hourCount > 1 ? ` · ${utcOffset(cell)} · 实例 ${cell.hourInstance}` : "";
  return `${cell?.startAt || "未知时间"} · ${count(cell)} requests${repeat}`;
}

function utcOffset(cell) {
  const time = new Date(cell?.startAt);
  if (Number.isNaN(time.getTime())) return "UTC";
  try {
    const parts = new Intl.DateTimeFormat("en-US", { timeZone: cell?.timezone || "UTC", timeZoneName: "shortOffset" }).formatToParts(time);
    return parts.find((part) => part.type === "timeZoneName")?.value?.replace("GMT", "UTC") || "UTC";
  } catch {
    return "UTC";
  }
}

function open(cell) {
  if (!cell?.startAt || !cell?.endAt) return;
  emit("open-bucket", heatmapBucket(cell, props.buckets));
}
</script>

<template>
  <section class="border border-edge-strong bg-surface p-4 shadow-print-sm">
    <div class="flex items-baseline justify-between gap-3">
      <div>
        <h2 class="font-num text-[11px] font-bold tracking-[0.14em] text-ink-faint">ACTIVITY HEATMAP</h2>
        <p class="mt-1 text-xs text-ink-mute">服务端小时聚合；点击格子下钻完整小时范围。</p>
      </div>
      <span class="font-num text-[10px] text-ink-faint">LOCAL TIME</span>
    </div>
    <div v-if="rows.length" class="mt-4 space-y-2 overflow-x-auto">
      <div v-for="[day, cells] in rows" :key="day" class="grid min-w-[570px] grid-cols-[78px_repeat(24,minmax(0,1fr))] gap-px">
        <span class="py-1 font-num text-[10px] text-ink-faint">{{ day }}</span>
        <button v-for="cell in cells" :key="`${cell.startAt}-${cell.hour}`" type="button" class="min-h-6 border border-edge text-[9px] font-num hover:border-edge-ink" :class="tone(cell)" :style="{ gridColumn: cell.gridColumn }" :title="detail(cell)" @click="open(cell)">
          <span class="block">{{ cell.hour }}</span><span v-if="cell.hourCount > 1" class="block text-[7px]">{{ utcOffset(cell) }} · {{ cell.hourInstance }}</span>
        </button>
      </div>
    </div>
    <div v-else class="mt-4 border border-dashed border-edge px-3 py-8 text-sm text-ink-mute">当前筛选没有热力图数据。</div>
  </section>
</template>
