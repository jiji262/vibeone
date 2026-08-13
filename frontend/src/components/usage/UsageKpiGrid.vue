<script setup>
import { computed, ref } from "vue";
import { deltaTone, kpiGroups } from "@/components/usage/usageKpiModel.js";

const props = defineProps({
  kpis: { type: Array, default: () => [] },
  priceCoverage: { type: Object, default: () => ({}) },
});

const secondGroup = ref("activity");
const groups = computed(() => kpiGroups(props.kpis));
const secondCards = computed(() => (secondGroup.value === "request" ? groups.value.request : groups.value.activity));

const VALUE_TONE = { cost: "text-ok", time: "text-info", plain: "text-ink" };
const DELTA_TONE = { up: "text-delta-up", down: "text-delta-down" };

function valueClass(tone) {
  return VALUE_TONE[tone] || VALUE_TONE.plain;
}

function deltaClass(delta) {
  return DELTA_TONE[deltaTone(delta)] || "text-ink-faint";
}

function coverage() {
  const priced = Number(props.priceCoverage?.pricedAttempts);
  const total = Number(props.priceCoverage?.totalAttempts);
  return Number.isFinite(priced) && Number.isFinite(total) && total > 0 ? `已定价尝试 ${priced}/${total}` : "价格覆盖未知";
}
</script>

<template>
  <section class="space-y-3">
    <div class="flex items-center justify-between">
      <h2 class="font-num text-[11px] font-bold tracking-[0.14em] text-ink-faint">OVERVIEW METRICS</h2>
      <span class="text-xs text-ink-mute">{{ coverage() }}</span>
    </div>

    <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
      <article v-for="card in groups.primary" :key="card.key" class="rounded-lg border border-edge bg-surface px-4 py-3 shadow-card">
        <div class="flex items-start justify-between gap-2">
          <span class="text-sm text-ink-mute">{{ card.label }}</span>
          <span v-if="card.delta" class="font-num text-xs" :class="deltaClass(card.delta)">{{ card.delta }}</span>
        </div>
        <div class="mt-2 truncate font-num text-2xl font-bold leading-none" :class="valueClass(card.tone)" :title="card.value">{{ card.value }}</div>
      </article>
    </div>

    <div class="inline-flex rounded-full bg-surface-side p-1">
      <button
        v-for="option in [['activity', '活动'], ['request', '请求']]"
        :key="option[0]"
        type="button"
        class="rounded-full px-3 py-1 font-num text-xs"
        :class="secondGroup === option[0] ? 'bg-ink text-surface' : 'text-ink-mute hover:bg-surface-hover'"
        @click="secondGroup = option[0]"
      >
        {{ option[1] }}
      </button>
    </div>

    <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
      <article v-for="card in secondCards" :key="card.key" class="rounded-lg border border-edge bg-surface px-4 py-3 shadow-card">
        <div class="flex items-start justify-between gap-2">
          <span class="text-sm text-ink-mute">{{ card.label }}</span>
          <span v-if="card.delta" class="font-num text-xs" :class="deltaClass(card.delta)">{{ card.delta }}</span>
        </div>
        <div class="mt-2 truncate font-num text-2xl font-bold leading-none" :class="valueClass(card.tone)" :title="card.value">{{ card.value }}</div>
      </article>
    </div>
  </section>
</template>
