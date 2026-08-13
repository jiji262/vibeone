<script setup>
import { computed } from "vue";

// 容器高度恒定、不带 v-if：此前用 v-if 直接增删 DOM 块，
// store.loading 每次刷新翻转一次，下方内容跟着上下跳，表现为页面闪烁。
const props = defineProps({
  loading: { type: Boolean, default: false },
  progress: { type: Object, default: () => ({}) },
});

const rows = computed(() => Object.values(props.progress || {}).filter((row) => row && typeof row === "object"));

const totals = computed(() => rows.value.reduce((sum, row) => ({
  completed: sum.completed + (Number(row.completed) || 0),
  total: sum.total + (Number(row.total) || 0),
}), { completed: 0, total: 0 }));

const determinate = computed(() => totals.value.total > 0);
const percent = computed(() => (determinate.value
  ? Math.min(100, Math.round((totals.value.completed / totals.value.total) * 100))
  : 0));

const label = computed(() => {
  if (determinate.value) return `正在扫描本地历史 · ${rows.value.map((row) => row.sourceID).filter(Boolean).join(" / ")}`;
  if (props.loading) return "正在按当前筛选更新本地聚合...";
  return "";
});
</script>

<template>
  <div class="h-11 rounded-lg border border-edge bg-surface-side px-3 py-2" role="status" aria-live="polite">
    <div class="flex items-center justify-between gap-3">
      <span class="truncate text-xs text-ink-mute">{{ label }}</span>
      <span v-if="determinate" class="font-num text-xs text-ink">{{ totals.completed }}/{{ totals.total }}</span>
    </div>
    <div class="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-surface-sunken">
      <div v-if="determinate" class="h-1 rounded-full bg-ink transition-[width]" :style="{ width: `${percent}%` }" />
      <div v-else-if="loading" class="h-1 w-1/3 animate-pulse rounded-full bg-ink" />
    </div>
  </div>
</template>
