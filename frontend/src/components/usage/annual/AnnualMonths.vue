<script setup>
import { computed } from "vue";
import { monthColumns } from "@/state/annualCharts.js";
import { compactText, costText, dayText, monthNames, usageTip } from "@/state/annualFormat.js";
import { legend } from "@/state/annualStory.js";
import { toneColor } from "@/utils/annualPoster/palette.js";

// 每个月一根横条,由这个月用过的日子接成,最早的一天在最左边;颜色与分享图上的同一天一致。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

// 最长那根横条大约有多少像素,由 annualCharts.css 里 .ar-month-stack 的宽度算出。
const LONGEST = { image: 285, pdf: 470 };
// 太窄的格子不描分隔线,否则几条线就把颜色盖没了。
const MIN_CUT_WIDTH = 4;
const LEGEND_LEVEL = 0.7;

function cellOf(day, { index, column }) {
  return {
    date: day.date,
    cut: index > 0 && day.share * column.height * LONGEST[props.view.format] >= MIN_CUT_WIDTH,
    style: { flexGrow: day.share, background: toneColor(props.view, day.tone, day.level) },
    tip: usageTip(dayText(day.date, props.view.locale), day, props.view),
  };
}

const rows = computed(() => {
  const names = monthNames(props.view.locale);
  return monthColumns(props.review).map((column) => ({
    month: column.month,
    name: names[column.month],
    value: column.tokens ? compactText(column.tokens, props.view.locale) : "",
    cost: costText(column.cost),
    share: column.height,
    cells: column.days.map((day, index) => cellOf(day, { index, column })),
  }));
});
const colors = computed(() => legend(props.review).map(({ name, tone }) => ({ name, tone, background: toneColor(props.view, tone, LEGEND_LEVEL) })));
</script>

<template>
  <div>
    <div class="ar-months">
      <div v-for="row in rows" :key="row.month" class="ar-month" :class="{ 'ar-idle': !row.value }">
        <span class="ar-month-name">{{ row.name }}</span>
        <div class="ar-month-plot">
          <div class="ar-month-stack" :style="{ '--ar-share': row.share }">
            <i v-for="cell in row.cells" :key="cell.date" :class="{ 'ar-cut': cell.cut }" :style="cell.style" :data-tip="cell.tip"></i>
          </div>
          <span class="ar-month-value">{{ row.value }}</span>
        </div>
        <span v-if="view.showCost" class="ar-month-cost">{{ row.cost }}</span>
      </div>
    </div>
    <ul v-if="colors.length" class="ar-legend">
      <li v-for="color in colors" :key="color.tone"><i class="ar-swatch" :style="{ background: color.background }"></i>{{ color.name }}</li>
    </ul>
  </div>
</template>
