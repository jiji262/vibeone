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
  <div class="flex flex-col overflow-hidden rounded-3xl bg-card shadow-card">
    <div class="flex items-baseline gap-3.5 px-[26px] pb-3 pt-[18px]">
      <span class="text-[17px] font-semibold tracking-[-0.01em]">按天</span>
      <span class="text-[13px] text-ink-3">点行展开构成</span>
      <span class="ml-auto font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">合计 {{ formatUSD(totalCost) }}</span>
    </div>
    <div class="grid grid-cols-[1fr_72px_1fr_88px_96px_30px] xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px] gap-3.5 px-[26px] pb-2.5 font-num text-[11.5px] font-medium tracking-[0.12em] text-ink-3">
      <span>日期</span><span class="hidden text-right xl:block">请求</span><span class="text-right">轮次</span><span>TOKEN 占比</span>
      <span class="text-right">命中率</span><span class="text-right">估算</span><span></span>
    </div>

    <div class="pb-2">
      <div v-for="day in rows" :key="day.date">
        <button
          type="button"
          class="grid w-full grid-cols-[1fr_72px_1fr_88px_96px_30px] xl:grid-cols-[1.2fr_96px_84px_1fr_96px_104px_30px] items-center gap-3.5 border-t border-grid px-[26px] py-3 text-left transition-colors hover:bg-well"
          @click="emit('toggle-row', day.date)"
        >
          <span class="font-num text-[14px] font-medium">{{ day.date }}</span>
          <span class="hidden text-right font-num text-[14px] xl:block">{{ day.providerCalls }}</span>
          <span class="text-right font-num text-[14px]">{{ day.turnsTotal }}</span>
          <span class="h-[7px] overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full bg-accent" :style="{ width: `${shareOf(day)}%` }"></span>
          </span>
          <span class="text-right font-num text-[14px] text-accent-ink">
            {{ day.hitRate === null ? "—" : `${formatPercent(day.hitRate)}%` }}
          </span>
          <span class="text-right font-num text-[14px] font-medium">{{ formatUSD(day.cost) }}</span>
          <span class="text-center text-[11px] text-ink-2">{{ expandedDate === day.date ? "▲" : "▼" }}</span>
        </button>

        <div v-if="expandedDate === day.date" class="mx-3 mb-2 rounded-xl bg-well-2 px-3.5 py-3.5">
          <div class="grid grid-cols-4 gap-2.5">
            <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
              <span class="text-[12px] text-ink-3">输入</span>
              <span class="font-num text-[15px] font-medium">{{ formatCompact(day.input) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
              <span class="text-[12px] text-ink-3">输出</span>
              <span class="font-num text-[15px] font-medium">{{ formatCompact(day.output) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
              <span class="text-[12px] text-ink-3">缓存读取</span>
              <span class="font-num text-[15px] font-medium text-accent-ink">{{ formatCompact(day.cacheRead) }}</span>
            </span>
            <span class="flex flex-col gap-0.5 rounded-lg bg-card px-3.5 py-2.5">
              <span class="text-[12px] text-ink-3">缓存写入</span>
              <span class="font-num text-[15px] font-medium">{{ formatCompact(day.cacheWrite) }}</span>
            </span>
          </div>
          <div class="mt-2.5 text-[13px] text-ink-2">
            有效轮次 {{ day.validTurnsTotal }} · 异常轮次 {{ day.invalidTurnsTotal }} · 合计 {{ formatCompact(day.total) }} token
          </div>
        </div>
      </div>

      <div v-if="rows.length === 0" class="px-[26px] py-10 text-center text-[13.5px] text-ink-3">
        这个时间段还没有记录
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-hairline bg-foot px-[26px] py-[11px] text-[13px] text-ink-2">
      <span>只统计 Cursor 流量，Claude Code 与 Codex 的请求不计入</span>
      <span>价格按公开档位估算，以渠道账单为准</span>
      <span class="xl:ml-auto">日期按 UTC 分天（用量页按本机时区）</span>
    </div>
  </div>
</template>
