<script setup>
import { computed } from "vue";

// KPI 卡右下角的 7 日迷你柱：最后一根用强调色，倒数第二根用中间色。
const props = defineProps({
  values: { type: Array, default: () => [] },
  height: { type: Number, default: 26 },
});

const bars = computed(() => {
  const values = props.values.map((value) => (Number.isFinite(Number(value)) ? Number(value) : 0));
  const max = Math.max(...values, 1);
  return values.map((value, index) => ({
    key: index,
    height: Math.max(3, Math.round((value / max) * props.height)),
    tone: index === values.length - 1 ? "bg-accent" : index === values.length - 2 ? "bg-spark-mid" : "bg-spark",
  }));
});
</script>

<template>
  <span class="flex items-end gap-[3px]" :style="{ height: `${height}px` }">
    <span
      v-for="bar in bars"
      :key="bar.key"
      class="w-[5px] rounded-[2px]"
      :class="bar.tone"
      :style="{ height: `${bar.height}px` }"
    ></span>
  </span>
</template>
