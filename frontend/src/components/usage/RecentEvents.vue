<script setup>
import { deriveTokens, estimateCost, formatCompact, formatUSD } from "@/state/usageMetrics";
import { computed } from "vue";

// 最近的上游调用明细。写入端只保留 500 条，这里最多拿 200 条，够回答
// 「刚才那次请求花了多少」，不做分页也不做全量归档。
const props = defineProps({
  events: { type: Array, default: () => [] },
});

const rows = computed(() =>
  props.events.map((event, index) => {
    const tokens = deriveTokens({
      promptTokensTotal: event.inputTokens + event.cacheReadTokens + event.cacheWriteTokens,
      requestTokensTotal: event.totalTokens,
      cacheReadTokens: event.cacheReadTokens,
      cacheWriteTokens: event.cacheWriteTokens,
    });
    const at = new Date(event.at);
    return {
      key: `${event.at}-${index}`,
      time: Number.isNaN(at.getTime())
        ? event.at
        : `${String(at.getMonth() + 1).padStart(2, "0")}-${String(at.getDate()).padStart(2, "0")} ${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`,
      model: event.model,
      provider: event.provider,
      input: event.inputTokens,
      output: event.outputTokens,
      cacheRead: event.cacheReadTokens,
      cost: estimateCost(tokens, event.model).total,
    };
  }),
);
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-baseline gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="text-[15px] font-semibold">最近请求</span>
      <span class="font-num text-[12.5px] text-ink-3">{{ rows.length }} 条</span>
    </div>

    <div
      v-if="rows.length === 0"
      class="px-6 py-8 text-[13.5px] leading-[1.8] text-ink-3"
    >
      还没有带模型归属的调用记录
    </div>

    <template v-else>
      <div class="grid grid-cols-[104px_1fr_120px_88px_88px_96px_92px] gap-3.5 border-b border-hairline bg-well/30 px-6 py-2.5 font-num text-[11px] font-semibold tracking-[0.08em] text-ink-3">
        <span>时间</span><span>模型</span><span>渠道</span>
        <span class="text-right">输入</span><span class="text-right">输出</span>
        <span class="text-right">缓存读取</span><span class="text-right">估算</span>
      </div>
      <div class="max-h-[420px] overflow-y-auto">
        <div
          v-for="row in rows"
          :key="row.key"
          class="grid grid-cols-[104px_1fr_120px_88px_88px_96px_92px] items-center gap-3.5 border-t border-hairline px-6 py-3 transition-colors first:border-t-0 hover:bg-well/55"
        >
          <span class="font-num text-[13px] text-ink-2">{{ row.time }}</span>
          <span class="truncate font-num text-[13px] font-medium">{{ row.model || "—" }}</span>
          <span class="truncate text-[13px] text-ink-2">{{ row.provider || "—" }}</span>
          <span class="text-right font-num text-[13px]">{{ formatCompact(row.input) }}</span>
          <span class="text-right font-num text-[13px]">{{ formatCompact(row.output) }}</span>
          <span class="text-right font-num text-[13px] text-cache-ink">{{ formatCompact(row.cacheRead) }}</span>
          <span class="text-right font-num text-[13px] font-semibold text-cost-ink">{{ formatUSD(row.cost) }}</span>
        </div>
      </div>
    </template>
  </section>
</template>
