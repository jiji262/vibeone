<script setup>
import { formatCompact, formatPercent, formatUSD } from "@/state/usageMetrics";

defineProps({
  rows: { type: Array, required: true },
  expandedDate: { type: String, default: "" },
  totalCost: { type: Number, default: 0 },
  shareOf: { type: Function, required: true },
});
const emit = defineEmits(["toggle-row"]);
</script>

<template>
  <div class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-baseline gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="text-[15px] font-semibold">按天</span>
      <span class="text-[12.5px] text-ink-3">点行展开构成</span>
      <span class="ml-auto font-num text-[12px] font-semibold text-cost-ink">合计 {{ formatUSD(totalCost) }}</span>
    </div>
    <div class="grid grid-cols-[1fr_72px_1fr_88px_96px_30px] gap-3.5 border-b border-hairline bg-well/30 px-6 py-2.5 font-num text-[11px] font-semibold tracking-[0.08em] text-ink-3 xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px]">
      <span>日期</span><span class="hidden text-right xl:block">请求</span><span class="text-right">轮次</span><span>TOKEN 占比</span>
      <span class="text-right">命中率</span><span class="text-right">估算</span><span></span>
    </div>

    <div>
      <div v-for="day in rows" :key="day.date" class="border-t border-hairline first:border-t-0">
        <button
          type="button"
          class="grid w-full grid-cols-[1fr_72px_1fr_88px_96px_30px] items-center gap-3.5 px-6 py-3 text-left transition-colors hover:bg-well/55 focus-visible:shadow-ring xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px]"
          @click="emit('toggle-row', day.date)"
        >
          <span class="font-num text-[13.5px] font-medium">{{ day.date }}</span>
          <span class="hidden text-right font-num text-[13.5px] xl:block">{{ day.providerCalls }}</span>
          <span class="text-right font-num text-[13.5px]">{{ day.turnsTotal }}</span>
          <span class="h-[6px] overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full bg-info" :style="{ width: `${shareOf(day)}%` }"></span>
          </span>
          <span class="text-right font-num text-[13.5px] text-cache-ink">
            {{ day.hitRate === null ? "—" : `${formatPercent(day.hitRate)}%` }}
          </span>
          <span class="text-right font-num text-[13.5px] font-semibold text-cost-ink">{{ formatUSD(day.cost) }}</span>
          <span class="text-center text-[11px] text-ink-2">{{ expandedDate === day.date ? "▲" : "▼" }}</span>
        </button>

        <div v-if="expandedDate === day.date" class="border-t border-hairline bg-well-2 px-6 py-4">
          <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <span class="flex flex-col gap-0.5 rounded-xl border border-hairline bg-card px-4 py-3 shadow-soft">
              <span class="text-[12px] text-ink-3">输入</span>
              <span class="font-num text-[15px] font-semibold">{{ formatCompact(day.input) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-xl border border-hairline bg-card px-4 py-3 shadow-soft">
              <span class="text-[12px] text-ink-3">输出</span>
              <span class="font-num text-[15px] font-semibold">{{ formatCompact(day.output) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-xl border border-hairline bg-card px-4 py-3 shadow-soft">
              <span class="text-[12px] text-ink-3">缓存读取</span>
              <span class="font-num text-[15px] font-semibold text-cache-ink">{{ formatCompact(day.cacheRead) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-xl border border-hairline bg-card px-4 py-3 shadow-soft">
              <span class="text-[12px] text-ink-3">缓存写入</span>
              <span class="font-num text-[15px] font-semibold">{{ formatCompact(day.cacheWrite) }}</span>
            </span>
          </div>
          <div class="mt-3 font-num text-[12.5px] text-ink-2">
            有效轮次 {{ day.validTurnsTotal }} · 异常轮次 {{ day.invalidTurnsTotal }} · 合计 {{ formatCompact(day.total) }} token
          </div>
        </div>
      </div>

      <div v-if="rows.length === 0" class="px-6 py-10 text-center text-[13.5px] text-ink-3">
        这个时间段还没有记录
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-hairline bg-foot px-6 py-3.5 text-[12.5px] text-ink-2">
      <span>只统计 Grok Build 流量，Claude Code 与 Codex 的请求不计入</span>
      <span>价格按公开档位估算，以渠道账单为准</span>
      <span class="xl:ml-auto">日期按 UTC 分天（用量页按本机时区）</span>
    </div>
  </div>
</template>
