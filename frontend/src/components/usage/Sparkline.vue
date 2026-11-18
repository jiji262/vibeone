<script setup>
import { computed } from "vue";

// KPI 卡右下角的 7 日迷你柱：最后一根用本卡的角色色实心，倒数第二根半透，其余更淡。
// class 写成静态字面量而不是拼接，tailwind 的扫描器才能生成对应工具类。
const TONE_BARS = {
  accent: ["bg-accent", "bg-accent/55", "bg-accent/20"],
  info: ["bg-info", "bg-info/55", "bg-info/20"],
  output: ["bg-output", "bg-output/55", "bg-output/20"],
  cache: ["bg-cache", "bg-cache/55", "bg-cache/20"],
  cost: ["bg-cost", "bg-cost/55", "bg-cost/20"],
  neutral: ["bg-ink-3", "bg-ink-3/55", "bg-ink-3/20"],
};

const props = defineProps({
  values: { type: Array, default: () => [] },
  height: { type: Number, default: 26 },
  // defineProps 会被提升到 setup() 外，validator 里不能引用 TONE_BARS，只能写字面量
  tone: {
    type: String,
    default: "accent",
    validator: (value) => ["accent", "info", "output", "cache", "cost", "neutral"].includes(value),
  },
});

const bars = computed(() => {
  const [head, mid, rest] = TONE_BARS[props.tone] || TONE_BARS.accent;
  const values = props.values.map((value) => (Number.isFinite(Number(value)) ? Number(value) : 0));
  const max = Math.max(...values, 1);
  return values.map((value, index) => ({
    key: index,
    height: Math.max(3, Math.round((value / max) * props.height)),
    tone: index === values.length - 1 ? head : index === values.length - 2 ? mid : rest,
  }));
});
</script>

<template>
  <span class="flex items-end gap-[3px]" :style="{ height: `${height}px` }">
    <span
      v-for="bar in bars"
      :key="bar.key"
      class="w-[5px] rounded-t-[2px]"
      :class="bar.tone"
      :style="{ height: `${bar.height}px` }"
    ></span>
  </span>
</template>
