<script setup>
import { computed } from "vue";
import { compactText, percentText } from "@/state/annualFormat.js";
import { partName } from "@/state/annualStory.js";

// token 的构成:一根百分之百的横条,底下逐项写明;颜色与用量页的缓存、输入、输出一致。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
});

const ORDER = ["cacheRead", "cacheWrite", "input", "output"];

const parts = computed(() => {
  const { totals } = props.review;
  return ORDER.filter((id) => totals.parts[id] > 0).map((id) => ({
    id,
    name: partName(id),
    share: totals.parts[id] / totals.tokens,
    tokens: compactText(totals.parts[id], props.view.locale),
    percent: percentText(totals.parts[id], totals.tokens, props.view.locale),
  }));
});
</script>

<template>
  <div class="ar-parts">
    <div class="ar-parts-bar"><i v-for="part in parts" :key="part.id" :class="`ar-part-${part.id}`" :style="{ flexGrow: part.share }"></i></div>
    <dl class="ar-parts-list">
      <div v-for="part in parts" :key="part.id">
        <dt><i class="ar-swatch" :class="`ar-part-${part.id}`"></i>{{ part.name }}</dt>
        <dd>{{ part.percent }}<span>{{ part.tokens }}</span></dd>
      </div>
    </dl>
  </div>
</template>
