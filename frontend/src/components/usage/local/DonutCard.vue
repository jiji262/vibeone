<script setup>
import { computed, ref } from "vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
import { DONUT_GEOMETRY, donutCenter } from "@/state/usageChartHover.js";
import { localDonutModel } from "@/state/usageLocalModel.js";

const props = defineProps({
  rankings: { type: Array, default: () => [] },
  dimension: { type: String, required: true },
  title: { type: String, required: true },
  icon: { type: String, default: "" },
});

// 分布卡只在 Token/费用之间切换,与 vibecafe 一致(时长在这里没有分布意义)。
const metric = ref("token");
const model = computed(() => localDonutModel(props.rankings, props.dimension, metric.value));

// 扇区与图例共用一个 active 下标 —— 这就是「双向联动」的全部实现:
// hover 谁写的都是同一个数,另一边跟着变,不需要额外的同步逻辑。
const active = ref(-1);
const center = computed(() => donutCenter(model.value.segments, active.value, {
  caption: metric.value === "cost" ? "费用" : "Tokens",
  value: model.value.totalText,
}));
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span v-if="icon" :class="icon" class="text-[18px] text-accent-ink"></span>
      <h2 class="text-[15px] font-semibold text-ink">{{ title }}</h2>
      <MetricToggle v-model="metric" class="ml-auto" :metrics="[['token', 'Token'], ['cost', '费用']]" />
    </div>

    <div v-if="model.segments.length" class="flex items-center gap-6 px-6 pb-6 pt-5" @mouseleave="active = -1">
      <div class="relative size-[128px] shrink-0">
        <!-- -rotate-90 把 0% 从三点钟转到十二点钟,与原先的 conic-gradient 起点一致 -->
        <svg class="size-full -rotate-90" :viewBox="`0 0 ${DONUT_GEOMETRY.box} ${DONUT_GEOMETRY.box}`" aria-hidden="true">
          <circle
            v-for="(segment, index) in model.segments"
            :key="segment.key"
            :cx="DONUT_GEOMETRY.center"
            :cy="DONUT_GEOMETRY.center"
            :r="DONUT_GEOMETRY.radius"
            fill="none"
            :stroke="segment.color"
            :stroke-width="active === index ? DONUT_GEOMETRY.activeWidth : DONUT_GEOMETRY.width"
            :stroke-dasharray="segment.dashArray"
            :stroke-dashoffset="segment.dashOffset"
            class="cursor-default transition-all"
            :class="active >= 0 && active !== index ? 'opacity-25' : 'opacity-100'"
            @mouseenter="active = index"
          ></circle>
        </svg>
        <!-- 中心区盖在环上,必须 pointer-events-none,否则鼠标从环滑向中心会丢焦点 -->
        <!-- 环心是圆的,方形文字框按 80%/92% 收窄,否则长模型名会压到环带上 -->
        <div class="pointer-events-none absolute inset-[21%] flex flex-col items-center justify-center">
          <span class="max-w-[80%] truncate font-num text-[10.5px] text-ink-3">{{ center.caption }}</span>
          <span class="max-w-[92%] truncate font-num text-[14.5px] font-semibold text-ink">{{ center.value }}</span>
          <span v-if="center.share" class="font-num text-[10.5px] text-ink-2">{{ center.share }}</span>
        </div>
      </div>
      <ul class="-mx-2 min-w-0 flex-1 space-y-0.5">
        <!-- tabindex 让键盘也能点亮扇区;数值本身已在文本里,读屏不依赖这层高亮 -->
        <li
          v-for="(segment, index) in model.segments"
          :key="segment.key"
          tabindex="0"
          class="flex items-center gap-2.5 rounded-md px-2 py-1.5 outline-none transition-colors focus-visible:shadow-ring"
          :class="active === index ? 'bg-well' : active >= 0 ? 'opacity-40' : 'hover:bg-well/60'"
          @mouseenter="active = index"
          @focus="active = index"
          @blur="active = -1"
        >
          <span class="size-[10px] shrink-0 rounded-full" :style="{ background: segment.color }"></span>
          <span class="min-w-0 flex-1 truncate font-num text-[12.5px] text-ink" :title="segment.key">{{ segment.key }}</span>
          <span class="font-num text-[12px] font-medium text-ink-2">{{ segment.valueText }}</span>
          <span class="w-12 text-right font-num text-[12px] text-ink-3">{{ segment.shareText }}</span>
        </li>
      </ul>
    </div>
    <p v-else class="px-6 py-8 text-[13px] text-ink-3">此范围内没有可分布的数据。</p>
  </section>
</template>
