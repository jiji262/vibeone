<script setup>
import { computed, ref } from "vue";
import MetricToggle from "@/components/usage/local/MetricToggle.vue";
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
</script>

<template>
  <section class="flex flex-col rounded-3xl bg-card px-[26px] pb-5 pt-5 shadow-card">
    <div class="flex items-center gap-3">
      <span v-if="icon" :class="icon" class="text-[17px] text-ink-2"></span>
      <h2 class="text-[15px] font-medium text-ink">{{ title }}</h2>
      <MetricToggle v-model="metric" class="ml-auto" :metrics="[['token', 'Token'], ['cost', '费用']]" />
    </div>

    <div v-if="model.segments.length" class="mt-4 flex items-center gap-6">
      <div class="grid size-[124px] shrink-0 place-items-center rounded-full" :style="{ background: model.gradient }">
        <span class="grid size-[92px] place-items-center rounded-full bg-card text-center">
          <span>
            <span class="block font-num text-[11px] text-ink-3">{{ metric === 'cost' ? '费用' : 'Tokens' }}</span>
            <span class="block font-num text-[15px] font-medium text-ink">{{ model.totalText }}</span>
          </span>
        </span>
      </div>
      <ul class="min-w-0 flex-1 space-y-1.5">
        <li v-for="segment in model.segments" :key="segment.key" class="flex items-center gap-2.5">
          <span class="size-[10px] shrink-0 rounded-[3px]" :style="{ background: segment.color }"></span>
          <span class="min-w-0 flex-1 truncate font-num text-[12.5px] text-ink-1" :title="segment.key">{{ segment.key }}</span>
          <span class="font-num text-[12px] text-ink-2">{{ segment.valueText }}</span>
          <span class="w-12 text-right font-num text-[12px] text-ink-3">{{ segment.shareText }}</span>
        </li>
      </ul>
    </div>
    <p v-else class="mt-4 text-[13px] text-ink-3">此范围内没有可分布的数据。</p>
  </section>
</template>
