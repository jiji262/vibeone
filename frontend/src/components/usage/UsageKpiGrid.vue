<script setup>
import { computed } from "vue";
import { formatDuration, formatMoney, formatTokens } from "@/state/usageFormat.js";

const props = defineProps({
  kpis: { type: Array, default: () => [] },
  priceCoverage: { type: Object, default: () => ({}) },
});

const cards = computed(() => props.kpis.filter((kpi) => kpi && typeof kpi === "object"));

function label(key) {
  return {
    estimatedCost: "预估费用", estimated_cost_micro_usd: "预估费用", totalTokens: "总 Token", total_tokens: "总 Token", tokens: "总 Token",
    inputTokens: "输入 Token", input_tokens: "输入 Token", outputTokens: "输出 Token", output_tokens: "输出 Token",
    cacheReadTokens: "缓存读取", cache_read_tokens: "缓存读取", cacheWriteTokens: "缓存写入", cache_write_tokens: "缓存写入",
    activeSeconds: "活跃时长", active_seconds: "活跃时长", totalSeconds: "总时长", total_seconds: "总时长",
    sessions: "Sessions", requests: "逻辑请求", attempts: "网络尝试", errors: "错误", retries: "重试", p95LatencyMillis: "P95 延迟", p95_latency_millis: "P95 延迟",
  }[key] || "未标记指标";
}

function value(kpi) {
  if (!kpi.known) return "—";
  const key = String(kpi.key || "");
  const number = Number(kpi.value);
  if (!Number.isFinite(number)) return "—";
  if (/cost/i.test(key)) return formatMoney(number / 1_000_000);
  if (/token/i.test(key)) return formatTokens(number);
  if (/seconds/i.test(key)) return formatDuration(number);
  if (/latency/i.test(key)) return `${Math.round(number)}ms`;
  return new Intl.NumberFormat("en-US").format(Math.round(number));
}

function delta(kpi) {
  const value = Number(kpi.delta);
  if (!Number.isFinite(value)) return "";
  return `${value > 0 ? "+" : ""}${Math.round(value * 100)}%`;
}

function coverage() {
  const priced = Number(props.priceCoverage?.pricedAttempts);
  const total = Number(props.priceCoverage?.totalAttempts);
  return Number.isFinite(priced) && Number.isFinite(total) && total > 0 ? `已定价尝试 ${priced}/${total}` : "价格覆盖未知";
}
</script>

<template>
  <section>
    <div class="mb-2 flex items-center justify-between">
      <h2 class="font-num text-[11px] font-bold tracking-[0.14em] text-ink-faint">OVERVIEW METRICS</h2>
      <span class="text-xs text-ink-mute">{{ coverage() }}</span>
    </div>
    <div v-if="cards.length" class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <article v-for="kpi in cards" :key="kpi.key" class="border border-edge-strong bg-surface px-4 py-3 shadow-print-sm">
        <div class="flex items-center justify-between gap-2 text-xs text-ink-mute">
          <span>{{ label(kpi.key) }}</span>
          <span v-if="delta(kpi)" class="font-num text-[10px] text-brand">{{ delta(kpi) }}</span>
        </div>
        <div class="mt-2 truncate font-num text-[25px] font-bold leading-none text-ink" :title="value(kpi)">{{ value(kpi) }}</div>
      </article>
    </div>
    <div v-else class="border border-dashed border-edge bg-surface px-4 py-5 text-sm text-ink-mute">当前筛选没有可展示的指标。</div>
  </section>
</template>
