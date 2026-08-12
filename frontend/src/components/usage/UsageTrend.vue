<script setup>
import { computed } from "vue";
import { chartBucket } from "@/state/usageDashboard.js";

const props = defineProps({ buckets: { type: Array, default: () => [] } });
const emit = defineEmits(["open-bucket"]);

function count(bucket) {
  const kpis = bucket?.kpis || {};
  return Number(kpis.requests ?? kpis.sessions ?? kpis.attempts ?? 0) || 0;
}

function asBucket(bucket) {
  return chartBucket(bucket);
}

const points = computed(() => {
  const buckets = props.buckets.filter((bucket) => bucket?.startAt || bucket?.bucketStartUTC);
  const max = Math.max(1, ...buckets.map(count));
  const width = Math.max(1, buckets.length - 1);
  return buckets.map((bucket, index) => ({ bucket, x: (index / width) * 100, y: 96 - (count(bucket) / max) * 82 }));
});

const polyline = computed(() => points.value.map((point) => `${point.x},${point.y}`).join(" "));

function title(point) {
  return `${point.bucket.startAt || point.bucket.bucketStartUTC} · ${count(point.bucket)} requests`;
}

function openPoint(event, point) {
  if (event.type === "keydown" && !["Enter", " ", "Spacebar"].includes(event.key)) return;
  event.preventDefault();
  emit("open-bucket", asBucket(point.bucket));
}
</script>

<template>
  <section class="border border-edge-strong bg-surface p-4 shadow-print-sm">
    <div class="flex items-baseline justify-between gap-3">
      <div>
        <h2 class="font-num text-[11px] font-bold tracking-[0.14em] text-ink-faint">DAILY TREND</h2>
        <p class="mt-1 text-xs text-ink-mute">服务端日聚合；点击节点查看同一时间窗内的事实。</p>
      </div>
      <span class="font-num text-[10px] text-ink-faint">{{ points.length }} BUCKETS</span>
    </div>
    <div v-if="points.length" class="mt-4 h-[190px] border-b border-l border-edge bg-surface-base px-2 py-2 text-brand">
      <svg class="h-full w-full overflow-visible" viewBox="0 0 100 100" preserveAspectRatio="none" role="img" aria-label="每日请求趋势">
        <polyline :points="polyline" fill="none" stroke="currentColor" stroke-width="1.2" vector-effect="non-scaling-stroke" />
        <g v-for="point in points" :key="point.bucket.startAt || point.bucket.bucketStartUTC" class="cursor-pointer text-brand" role="button" tabindex="0" :aria-label="title(point)" @click="openPoint($event, point)" @keydown="openPoint($event, point)">
          <title>{{ title(point) }}</title>
          <circle :cx="point.x" :cy="point.y" r="2.1" fill="currentColor" vector-effect="non-scaling-stroke" />
        </g>
      </svg>
    </div>
    <div v-else class="mt-4 border border-dashed border-edge px-3 py-8 text-sm text-ink-mute">当前筛选没有日聚合数据。</div>
  </section>
</template>
