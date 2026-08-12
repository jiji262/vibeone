<script setup>
import { computed } from "vue";
import { formatMoney, formatTokens } from "@/state/usageFormat";

const props = defineProps({ detail: { type: Object, default: null } });
const attempts = computed(() => props.detail?.attempts || []);
const tokenFields = [
  ["inputNonCached", "输入"], ["inputCacheRead", "缓存读取"], ["inputCacheWrite", "缓存写入"],
  ["inputCacheWrite5m", "5 分钟写入"], ["inputCacheWrite1h", "1 小时写入"], ["inputCacheWriteUnknown", "未知窗口写入"],
  ["outputNonReasoning", "输出"], ["outputReasoning", "推理输出"],
];

function costText(microUSD) {
  return typeof microUSD === "number" ? formatMoney(microUSD / 1_000_000) : "—";
}

function visibleTokens(usage) {
  return tokenFields.filter(([key]) => typeof usage?.[key] === "number");
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="border-b border-edge-soft px-4 py-3">
      <h2 class="text-[14px] font-bold text-ink">费用</h2>
      <p class="mt-1 text-[11px] text-ink-faint">逻辑请求计数始终为 1；每个可计费 attempt 分别展示。</p>
    </div>
    <div v-if="attempts.length" class="divide-y divide-edge-soft">
      <article v-for="attempt in attempts" :key="attempt.id" class="px-4 py-4">
        <div class="flex flex-wrap items-baseline justify-between gap-2">
          <h3 class="font-num text-[13px] font-bold text-ink">Attempt {{ attempt.attemptNumber || "—" }} · {{ attempt.model || "—" }}</h3>
          <span class="font-num text-[13px] text-ink">{{ costText(attempt.costMicroUsd) }}</span>
        </div>
        <dl class="mt-3 grid grid-cols-1 gap-x-4 gap-y-2 text-[11.5px] sm:grid-cols-2">
          <div><dt class="text-ink-faint">定价快照</dt><dd class="mt-0.5 font-num text-ink">{{ attempt.pricingSnapshotId || "未匹配" }}</dd></div>
          <div><dt class="text-ink-faint">未知价格原因</dt><dd class="mt-0.5 text-ink">{{ attempt.costCovered ? "—" : (attempt.costUnknownReason || "未知") }}</dd></div>
          <div class="sm:col-span-2"><dt class="text-ink-faint">计算公式</dt><dd class="mt-0.5 break-words font-num text-ink">{{ attempt.costFormula || "—" }}</dd></div>
        </dl>
        <div class="mt-3 flex flex-wrap gap-x-3 gap-y-1 border-t border-edge-soft pt-3 text-[11px]">
          <span v-for="[key, label] in visibleTokens(attempt.tokenUsage)" :key="key" class="font-num text-ink-mute">{{ label }} {{ formatTokens(attempt.tokenUsage[key]) }}</span>
          <span v-if="visibleTokens(attempt.tokenUsage).length === 0" class="text-ink-mute">没有可计费 Token 分量</span>
        </div>
      </article>
    </div>
    <p v-else class="px-4 py-6 text-[12px] text-ink-mute">当前请求没有 attempt 费用快照。</p>
  </section>
</template>
