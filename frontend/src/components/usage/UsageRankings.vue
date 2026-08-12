<script setup>
import { computed } from "vue";
import { formatMoney, formatTokens } from "@/state/usageFormat.js";
import { rankingKinds, rankingTokenTotal } from "@/state/usageDashboard.js";

const props = defineProps({
  rankings: { type: [Array, Object], default: () => [] },
  query: { type: Object, required: true },
});
const emit = defineEmits(["open-filter"]);

const definitions = {
  tools: { dimensions: ["tool", "tools"], queryKey: "tools", label: "工具" },
  models: { dimensions: ["model", "models"], queryKey: "models", label: "模型" },
  projects: { dimensions: ["project", "projects"], queryKey: "projects", label: "项目" },
};

function allRows() {
  if (Array.isArray(props.rankings)) return props.rankings;
  return Object.entries(props.rankings || {}).flatMap(([dimension, values]) =>
    Array.isArray(values) ? values.map((value) => ({ dimension, ...value })) : []);
}

function rows(kind) {
  return allRows().filter((row) => definitions[kind].dimensions.includes(row?.dimension));
}

function metric(row) {
  const total = rankingTokenTotal(row?.kpis?.tokenUsage);
  return total === null ? "—" : formatTokens(total);
}

function cost(row) {
  const value = Number(row?.estimatedCostMicroUsd);
  return Number.isFinite(value) ? formatMoney(value / 1_000_000) : "—";
}

function open(kind, row) {
  const definition = definitions[kind];
  const current = Array.isArray(props.query[definition.queryKey]) ? props.query[definition.queryKey] : [];
  emit("open-filter", { ...props.query, [definition.queryKey]: [...new Set([...current, row.key])] });
}

const kinds = computed(rankingKinds);
</script>

<template>
  <section class="border border-edge-strong bg-surface p-4 shadow-print-sm">
    <div>
      <h2 class="font-num text-[11px] font-bold tracking-[0.14em] text-ink-faint">RANKINGS</h2>
      <p class="mt-1 text-xs text-ink-mute">服务端排行；点击条目将同一筛选口径下钻。</p>
    </div>
    <div class="mt-4 grid gap-4 xl:grid-cols-3">
      <div v-for="kind in kinds" :key="kind" class="min-w-0 border-l-2 border-brand pl-3">
        <h3 class="text-sm font-bold text-ink">{{ definitions[kind].label }}</h3>
        <div v-if="rows(kind).length" class="mt-2 space-y-1">
          <button v-for="row in rows(kind)" :key="row.key" type="button" class="flex w-full items-center gap-2 border-b border-edge-soft py-1.5 text-left hover:bg-surface-hover" @click="open(kind, row)">
            <span class="min-w-0 flex-1 truncate font-num text-xs text-ink">{{ row.key }}</span>
            <span class="font-num text-[10px] text-ink-mute">{{ metric(row) }}</span>
            <span class="font-num text-[10px] text-ink-faint">{{ cost(row) }}</span>
          </button>
        </div>
        <p v-else class="mt-2 text-xs text-ink-faint">暂无排行数据</p>
      </div>
    </div>
  </section>
</template>
