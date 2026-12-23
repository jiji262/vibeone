<script setup>
import { computed } from "vue";
import { monthColumns } from "@/state/annualCharts.js";
import { compactText, costText, dayText, monthNames, usageTip } from "@/state/annualFormat.js";
import { toneColor } from "@/utils/annualPoster/palette.js";

// 每个月一根柱子,由这个月用过的日子摞成,最早的一天在最下面;颜色与分享图上的同一天一致。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

// 最高那根柱子的像素高度,与 annualCharts.css 里 .ar-month-stack 的算法一致。
const TALLEST = 214;
// 太薄的格子不描分隔线,否则几条线就把颜色盖没了。
const MIN_CUT_HEIGHT = 4;

function cellOf(day, column) {
  return {
    date: day.date,
    cut: day.share * column.height * TALLEST >= MIN_CUT_HEIGHT,
    style: { flexGrow: day.share, background: toneColor(props.view, day.tone, day.level) },
    tip: usageTip(dayText(day.date, props.view.locale), day, props.view),
  };
}

const columns = computed(() => {
  const names = monthNames(props.view.locale);
  return monthColumns(props.review).map((column) => ({
    month: column.month,
    name: names[column.month],
    value: column.tokens ? compactText(column.tokens, props.view.locale) : "",
    cost: costText(column.cost),
    height: column.height,
    cells: column.days.map((day) => cellOf(day, column)),
  }));
});
</script>

<template>
  <div class="ar-months">
    <div v-for="column in columns" :key="column.month" class="ar-month" :class="{ 'ar-idle': !column.value }">
      <div class="ar-month-plot">
        <span class="ar-month-value">{{ column.value }}</span>
        <div class="ar-month-stack" :style="{ '--ar-share': column.height }">
          <i v-for="cell in column.cells" :key="cell.date" :class="{ 'ar-cut': cell.cut }" :style="cell.style" :data-tip="cell.tip"></i>
        </div>
      </div>
      <span class="ar-month-name">{{ column.name }}</span>
      <span v-if="view.showCost" class="ar-month-cost">{{ column.cost }}</span>
    </div>
  </div>
</template>
