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
  <section class="flex flex-col overflow-hidden rounded-3xl bg-card shadow-card">
    <div class="flex items-baseline gap-3.5 px-[26px] pb-3 pt-[18px]">
      <span class="text-[17px] font-semibold tracking-[-0.01em]">最近请求</span>
      <span class="text-[13px] text-ink-3">{{ rows.length }} 条</span>
    </div>

    <div
      v-if="rows.length === 0"
      class="px-[26px] pb-6 text-[13.5px] leading-[1.8] text-ink-3"
    >
      还没有带模型归属的调用记录
    </div>

    <template v-else>
      <div class="grid grid-cols-[104px_1fr_120px_88px_88px_96px_92px] gap-3.5 px-[26px] pb-2.5 font-num text-[11.5px] font-medium tracking-[0.12em] text-ink-3">
        <span>时间</span><span>模型</span><span>渠道</span>
        <span class="text-right">输入</span><span class="text-right">输出</span>
        <span class="text-right">缓存读取</span><span class="text-right">估算</span>
      </div>
      <div class="max-h-[420px] overflow-y-auto pb-2">
        <div
          v-for="row in rows"
          :key="row.key"
          class="grid grid-cols-[104px_1fr_120px_88px_88px_96px_92px] items-center gap-3.5 border-t border-grid px-[26px] py-2.5"
        >
          <span class="font-num text-[13px] text-ink-2">{{ row.time }}</span>
          <span class="truncate font-num text-[13.5px]">{{ row.model || "—" }}</span>
          <span class="truncate text-[13px] text-ink-2">{{ row.provider || "—" }}</span>
          <span class="text-right font-num text-[13.5px]">{{ formatCompact(row.input) }}</span>
          <span class="text-right font-num text-[13.5px]">{{ formatCompact(row.output) }}</span>
          <span class="text-right font-num text-[13.5px] text-accent-ink">{{ formatCompact(row.cacheRead) }}</span>
          <span class="text-right font-num text-[13.5px] font-medium">{{ formatUSD(row.cost) }}</span>
        </div>
      </div>
    </template>
  </section>
</template>
