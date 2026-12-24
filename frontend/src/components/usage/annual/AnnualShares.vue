<script setup>
import { computed } from "vue";
import { compactText, costText, monthNames, monthTitle, percentText, tokenWord, usageTip } from "@/state/annualFormat.js";
import { monthlyBars } from "@/state/annualSections.js";
import { OTHER_TONE, toneColor } from "@/utils/annualPoster/palette.js";

// 工具或模型一行一个。PDF 里中间是十二个月的小柱子;长图放不下,改成每行下面一根按用量画的横条。
// 模型用它在分享图上的颜色;工具没有颜色,用灰色。
const props = defineProps({
  // [{ label, monthly, tokens, cost, tone? }],用得多的在前
  items: { type: Array, required: true },
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

const BAR_LEVEL = 0.7;
// 比这更长的名字允许换行,不然会把旁边的数字挤没。
const LONG_NAME = 24;
// 月份名放不全,隔两个月标一个。
const LABEL_EVERY = 3;

const byMonth = computed(() => monthlyBars(props.review, props.view.format));
const months = computed(() => monthNames(props.view.locale).map((name, month) => (month % LABEL_EVERY === 0 ? name : "")));
// 一行费用都没有时,不留一整列「—」
const showCost = computed(() => props.view.showCost && props.items.some((item) => costText(item.cost)));

// 排第一的不一定最多:「其他模型」总在最后,加起来可能比谁都多。
const most = computed(() => Math.max(...props.items.map((item) => item.tokens)));
const colorOf = ({ tone }) => toneColor(props.view, tone ?? OTHER_TONE, BAR_LEVEL);

function monthlyOf(item) {
  const highest = Math.max(1, ...item.monthly);
  const background = colorOf(item);
  return item.monthly.map((tokens, month) => ({
    style: tokens ? { height: `${(tokens / highest) * 100}%`, background } : null,
    tip: tokens ? usageTip(monthTitle(month, props.view.locale), { tokens }, props.view) : null,
  }));
}

const rows = computed(() => props.items.map((item) => ({
  label: item.label,
  long: String(item.label).length > LONG_NAME,
  line: { width: `${(item.tokens / most.value) * 100}%`, background: colorOf(item) },
  bars: byMonth.value ? monthlyOf(item) : [],
  tokens: compactText(item.tokens, props.view.locale),
  percent: percentText(item.tokens, props.review.totals.tokens, props.view.locale),
  cost: costText(item.cost) || "—",
})));
</script>

<template>
  <table class="ar-shares" :class="byMonth ? 'ar-shares-months' : 'ar-shares-bars'">
    <thead>
      <tr>
        <td></td>
        <th v-if="byMonth" scope="col" class="ar-shares-months-column"><span class="ar-bars"><span v-for="(month, index) in months" :key="index">{{ month }}</span></span></th>
        <th scope="col" class="ar-shares-token">{{ tokenWord(view.locale) }}</th>
        <th scope="col" class="ar-shares-percent">占比</th>
        <th v-if="showCost" scope="col" class="ar-shares-cost">费用</th>
      </tr>
    </thead>
    <tbody>
      <template v-for="row in rows" :key="String(row.label)">
        <tr>
          <th scope="row" :class="{ 'ar-long': row.long }">{{ row.label }}</th>
          <td v-if="byMonth">
            <span class="ar-bars">
              <span v-for="(bar, month) in row.bars" :key="month"><i v-if="bar.style" :style="bar.style" :data-tip="bar.tip"></i></span>
            </span>
          </td>
          <td>{{ row.tokens }}</td>
          <td>{{ row.percent }}</td>
          <td v-if="showCost">{{ row.cost }}</td>
        </tr>
        <tr v-if="!byMonth" class="ar-share-line" aria-hidden="true"><td :colspan="showCost ? 4 : 3"><i :style="row.line"></i></td></tr>
      </template>
    </tbody>
  </table>
</template>
