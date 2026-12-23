<script setup>
import { computed } from "vue";
import { compactText, costText, monthNames, monthTitle, percentText, tokenWord, usageTip } from "@/state/annualFormat.js";
import { OTHER_TONE, toneColor } from "@/utils/annualPoster/palette.js";

// 工具或模型一行一个:十二个月的小柱子,加上 token、占比和费用。
// 模型的柱子用它在分享图上的颜色,这张表因此就是图例;工具没有颜色,用灰色。
const props = defineProps({
  // [{ label, monthly, tokens, cost, tone? }],用得多的在前
  items: { type: Array, required: true },
  total: { type: Number, required: true },
  view: { type: Object, required: true },
  // 只用过一个月时,小柱子没有可比的,不画
  bars: { type: Boolean, default: true },
});

const BAR_LEVEL = 0.7;
// 比这更长的名字在窄窗口里换行,不然会把小柱子挤没。
const LONG_NAME = 20;

const months = computed(() => monthNames(props.view.locale));
// 一行费用都没有时,不留一整列「—」
const showCost = computed(() => props.view.showCost && props.items.some((item) => costText(item.cost)));

const colorOf = ({ tone }) => toneColor(props.view, tone ?? OTHER_TONE, BAR_LEVEL);

function barsOf(item) {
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
  // 手机上小柱子收起来,颜色改画在名字前面
  swatch: props.bars && item.tone !== undefined ? { "--ar-tone": colorOf(item) } : null,
  bars: barsOf(item),
  tokens: compactText(item.tokens, props.view.locale),
  percent: percentText(item.tokens, props.total, props.view.locale),
  cost: costText(item.cost) || "—",
})));
</script>

<template>
  <table class="ar-shares" :class="{ 'ar-shares-plain': !bars }">
    <thead>
      <tr>
        <td></td>
        <th v-if="bars" scope="col"><span class="ar-bars"><span v-for="month in months" :key="month">{{ month }}</span></span></th>
        <th scope="col">{{ tokenWord(view.locale) }}</th>
        <th scope="col">占比</th>
        <th v-if="showCost" scope="col">费用</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="row in rows" :key="String(row.label)">
        <th scope="row" :class="{ 'ar-toned': row.swatch, 'ar-long': row.long }" :style="row.swatch">{{ row.label }}</th>
        <td v-if="bars">
          <span class="ar-bars">
            <span v-for="(bar, month) in row.bars" :key="month"><i v-if="bar.style" :style="bar.style" :data-tip="bar.tip"></i></span>
          </span>
        </td>
        <td>{{ row.tokens }}</td>
        <td>{{ row.percent }}</td>
        <td v-if="showCost">{{ row.cost }}</td>
      </tr>
    </tbody>
  </table>
</template>
