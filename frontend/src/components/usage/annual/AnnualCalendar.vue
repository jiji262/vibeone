<script setup>
import { computed } from "vue";
import { calendarParts } from "@/state/annualCharts.js";
import { dayText, monthNames, usageTip, weekdayNames } from "@/state/annualFormat.js";
import { toneColor } from "@/utils/annualPoster/palette.js";

// 一年的日历:一列一周,周一在最上;颜色是当月主力模型,深浅是用量。长图里拆成上下半年两块。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

// 靠右的几列,悬停文字向左展开,不顶出页面。
const EDGE_WEEKS = 8;
const WEEKDAYS = 7;

// 只标周一、周三、周五,够认出行就行。
const weekdays = computed(() => weekdayNames(props.view.locale).map((name, index) => (index % 2 === 0 && index < 5 ? name : "")));

function cellOf({ date, day, level }, { index, offset, weeks }) {
  return {
    date,
    edge: Math.floor((index + offset) / WEEKDAYS) >= weeks - EDGE_WEEKS,
    style: {
      ...(index === 0 ? { gridRowStart: offset + 1 } : {}),
      ...(day ? { background: toneColor(props.view, day.tone, level) } : {}),
    },
    tip: day ? usageTip(dayText(date, props.view.locale), day, props.view) : null,
  };
}

const parts = computed(() => {
  const names = monthNames(props.view.locale);
  return calendarParts(props.review, props.view.format === "image").map(({ offset, weeks, cells, months }) => ({
    weeks,
    months: months.map(({ month, week }) => ({ name: names[month], column: week + 1 })),
    cells: cells.map((cell, index) => cellOf(cell, { index, offset, weeks })),
  }));
});
</script>

<template>
  <div class="ar-calendar">
    <div v-for="part in parts" :key="part.months[0].name" class="ar-calendar-part" :style="{ '--ar-weeks': part.weeks }">
      <div class="ar-calendar-months">
        <span v-for="month in part.months" :key="month.column" :style="{ gridColumnStart: month.column }">{{ month.name }}</span>
      </div>
      <div class="ar-calendar-weekdays"><span v-for="(name, index) in weekdays" :key="index">{{ name }}</span></div>
      <div class="ar-calendar-days">
        <i v-for="cell in part.cells" :key="cell.date" :class="{ 'ar-tip-end': cell.edge }" :style="cell.style" :data-tip="cell.tip"></i>
      </div>
    </div>
  </div>
</template>
