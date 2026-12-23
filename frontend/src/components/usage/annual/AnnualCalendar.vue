<script setup>
import { computed } from "vue";
import { calendarGrid } from "@/state/annualCharts.js";
import { dayText, monthNames, usageTip, weekdayNames } from "@/state/annualFormat.js";
import { toneColor } from "@/utils/annualPoster/palette.js";

// 一年的日历:一列一周,周一在最上;颜色是当月主力模型,深浅是用量。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

// 靠右的几列,悬停文字向左展开,不顶出页面。
const EDGE_WEEKS = 8;
const WEEKDAYS = 7;

const grid = computed(() => calendarGrid(props.review));
const months = computed(() => {
  const names = monthNames(props.view.locale);
  return grid.value.months.map(({ month, week }) => ({ name: names[month], column: week + 1 }));
});
// 只标周一、周三、周五,够认出行就行。
const weekdays = computed(() => weekdayNames(props.view.locale).map((name, index) => (index % 2 === 0 && index < 5 ? name : "")));

const cells = computed(() => grid.value.cells.map(({ date, day, level }, index) => ({
  date,
  edge: Math.floor((index + grid.value.offset) / WEEKDAYS) >= grid.value.weeks - EDGE_WEEKS,
  style: {
    ...(index === 0 ? { gridRowStart: grid.value.offset + 1 } : {}),
    ...(day ? { background: toneColor(props.view, day.tone, level) } : {}),
  },
  tip: day ? usageTip(dayText(date, props.view.locale), day, props.view) : null,
})));
</script>

<template>
  <div class="ar-calendar" :style="{ '--ar-weeks': grid.weeks }">
    <div class="ar-calendar-months">
      <span v-for="month in months" :key="month.column" :style="{ gridColumnStart: month.column }">{{ month.name }}</span>
    </div>
    <div class="ar-calendar-weekdays"><span v-for="(name, index) in weekdays" :key="index">{{ name }}</span></div>
    <div class="ar-calendar-days">
      <i v-for="cell in cells" :key="cell.date" :class="{ 'ar-tip-end': cell.edge }" :style="cell.style" :data-tip="cell.tip"></i>
    </div>
  </div>
</template>
