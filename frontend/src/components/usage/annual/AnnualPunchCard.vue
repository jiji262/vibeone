<script setup>
import { computed } from "vue";
import { punchCard } from "@/state/annualCharts.js";
import { usageTip, weekdayNames, weekdayTitle } from "@/state/annualFormat.js";

// 一周七天、一天二十四小时的用量:圆的面积与 token 数成正比。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

const LABEL_EVERY = 3;
// 靠右的几个钟点,悬停文字向左展开。
const EDGE_HOURS = 20;
// 用得再少也留一个看得见的点。
const SMALLEST = 0.08;

const rows = computed(() => {
  const { locale } = props.view;
  const names = weekdayNames(locale);
  return punchCard(props.review.hours).rows.map((cells, weekday) => ({
    name: names[weekday],
    cells: cells.map(({ tokens, size }, hour) => ({
      style: tokens ? { transform: `scale(${Math.max(SMALLEST, size).toFixed(3)})` } : null,
      tip: tokens ? usageTip(`${weekdayTitle(weekday, locale)} ${hour}:00–${hour + 1}:00`, { tokens }, props.view) : null,
    })),
  }));
});
const hours = computed(() => rows.value[0].cells.map((_, hour) => (hour % LABEL_EVERY === 0 ? `${hour}:00` : "")));
</script>

<template>
  <div class="ar-punch">
    <template v-for="row in rows" :key="row.name">
      <span class="ar-punch-name">{{ row.name }}</span>
      <span v-for="(cell, hour) in row.cells" :key="hour" class="ar-punch-cell" :class="{ 'ar-tip-end': hour >= EDGE_HOURS }" :data-tip="cell.tip">
        <i v-if="cell.style" :style="cell.style"></i>
      </span>
    </template>
    <span></span>
    <span v-for="(label, hour) in hours" :key="hour" class="ar-punch-hour">{{ label }}</span>
  </div>
</template>
