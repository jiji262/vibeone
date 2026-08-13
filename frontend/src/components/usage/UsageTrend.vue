<script setup>
import { computed, ref } from "vue";
import { chartBucket } from "@/state/usageDashboard.js";
import { TREND_METRICS, trendSeries } from "@/components/usage/usageChartModel.js";

const props = defineProps({ buckets: { type: Array, default: () => [] } });
const emit = defineEmits(["open-bucket"]);

const metric = ref("token");
const series = computed(() => trendSeries(props.buckets, metric.value));
const peak = computed(() => series.value.reduce((best, point) => (point.total.length > best.length ? point.total : best), ""));

const SEGMENT_TONE = {
  output: "bg-ink",
  input: "bg-ink/55",
  cache: "bg-ink/20",
  cost: "bg-ok",
  duration: "bg-info",
};

const LEGEND = [["output", "输出"], ["input", "输入"], ["cache", "缓存"]];

function tone(key) {
  return SEGMENT_TONE[key] || "bg-ink";
}

function open(point) {
  emit("open-bucket", chartBucket(point.bucket));
}
</script>

<template>
  <section class="rounded-lg border border-edge bg-surface p-4 shadow-card">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-sm font-bold text-ink">每日趋势</h2>
      <div class="flex items-center gap-3">
        <div v-if="metric === 'token'" class="flex items-center gap-2">
          <span v-for="[key, label] in LEGEND" :key="key" class="flex items-center gap-1 text-[11px] text-ink-mute">
            <span class="inline-block h-2 w-2 rounded-sm" :class="tone(key)" />{{ label }}
          </span>
        </div>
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
    </div>

    <div v-if="series.length" class="mt-4">
      <div class="flex items-end gap-2 border-b border-l border-edge-soft px-2" style="height: 200px">
        <button
          v-for="point in series"
          :key="point.bucket.startAt || point.bucket.bucketStartUTC"
          type="button"
          class="group flex h-full flex-1 flex-col justify-end"
          :title="`${point.label} · ${point.total}`"
          @click="open(point)"
        >
          <span
            v-for="segment in point.segments"
            :key="segment.key"
            class="w-full first:rounded-t-md group-hover:opacity-80"
            :class="tone(segment.key)"
            :style="{ height: `${segment.height}%` }"
          />
        </button>
      </div>
      <div class="mt-1 flex gap-2 px-2">
        <span v-for="point in series" :key="`${point.label}-label`" class="flex-1 text-center font-num text-[10px] text-ink-faint">{{ point.label }}</span>
      </div>
      <p class="mt-2 font-num text-[10px] text-ink-faint">峰值 {{ peak }}</p>
    </div>
    <div v-else class="mt-4 rounded-lg border border-dashed border-edge px-3 py-8 text-sm text-ink-mute">当前筛选没有日聚合数据。</div>
  </section>
</template>
