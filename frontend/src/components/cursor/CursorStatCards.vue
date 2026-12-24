<script setup>
import Tooltip from "@/components/ui/Tooltip.vue";
import { showModal } from "@/composables/useModal";
import { appState, saveIncludeCacheWriteInHitRate } from "@/state/appState";
import { cacheCoverageForScope, cacheRateForScope } from "@/state/cacheMetrics";
import {
  deriveTokens,
  estimateCost,
  formatFull,
  formatPercent,
  formatUSD,
  splitCompact,
} from "@/state/usageMetrics";
import { computed } from "vue";

const tokens = computed(() => deriveTokens(appState.homeMetrics));
const includeCacheWrite = computed(() => appState.includeCacheWriteInHitRate);
const recentLimit = computed(() => appState.homeMetrics.recentCache?.lastNLimit || 0);
const recentLabel = computed(() => (recentLimit.value > 0 ? `最近 ${recentLimit.value} 次` : "最近调用"));
const recentWindow = computed(() => appState.homeMetrics.recentCache?.lastN || {});
const recentCache = computed(() => recentWindow.value.cache || {});
const cacheHitRate = computed(() => cacheRateForScope(recentCache.value, includeCacheWrite.value));
const cacheCoverage = computed(() => cacheCoverageForScope(recentCache.value, includeCacheWrite.value));
const cost = computed(() => estimateCost(tokens.value));
const requestTokens = computed(() => splitCompact(tokens.value.request));

function scopedRate(cache) {
  return cacheRateForScope(cache, includeCacheWrite.value);
}

function percentText(value, digits = 1) {
  const formatted = formatPercent(value, digits);
  return formatted === "—" ? formatted : `${formatted}%`;
}

const cacheTooltip = computed(() => {
  const windows = appState.homeMetrics.recentCache || {};
  return [
    `命中率算法：${includeCacheWrite.value ? "计入缓存写入" : "默认"}`,
    `最近 24 小时 ${percentText(scopedRate(windows.last24Hours?.cache))}`,
    `最近 7 天 ${percentText(scopedRate(windows.last7Days?.cache))}`,
    `${recentLabel.value} ${percentText(cacheHitRate.value)} · 有缓存数据 ${percentText(cacheCoverage.value)}`,
    `历史累计 ${percentText(scopedRate(appState.homeMetrics.cache))}`,
    "渠道没有报告缓存数据的请求，不计入命中率。",
  ].join("\n");
});

async function handleToggleCacheScope() {
  const result = await saveIncludeCacheWriteInHitRate(!includeCacheWrite.value);
  if (!result?.ok) {
    await showModal({ title: "保存失败", content: String(result?.error || "命中率算法切换未能保存"), showCancel: false });
  }
}
</script>

<template>
  <div class="flex flex-col gap-3.5 pt-1">
    <div class="center-row gap-2.5">
      <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">本机统计 · 仅 Grok Build 流量</span>
      <span class="h-px flex-1 bg-hairline"></span>
    </div>

    <div class="grid grid-cols-2 gap-4 lg:grid-cols-[1.2fr_1fr_1fr_1fr]">
      <div class="rounded-2xl border border-hairline bg-card px-5 py-4 shadow-soft transition-colors hover:border-hairline-strong">
        <div class="center-row gap-2 text-[13px] font-medium text-ink-2">
          <span class="size-2 shrink-0 rounded-full bg-cache"></span>
          {{ recentLabel }}缓存命中率<Tooltip :content="cacheTooltip" />
        </div>
        <!-- 缓存是 cache 青：accent 在这套界面里只表示中继 / 选中 -->
        <div class="mt-2.5 font-num text-[38px] font-semibold leading-none tracking-[-0.03em] text-cache-ink">
          {{ percentText(cacheHitRate) }}
        </div>
        <div class="mt-3 h-[6px] overflow-hidden rounded-full bg-track-2">
          <span class="block h-full rounded-full bg-cache transition-[width] duration-300" :style="{ width: `${(cacheHitRate || 0) * 100}%` }"></span>
        </div>
        <button
          type="button"
          class="mt-2.5 text-left text-[12.5px] text-ink-2 underline decoration-hairline-strong underline-offset-[3px] transition-colors hover:text-ink focus-visible:shadow-ring"
          @click="handleToggleCacheScope"
        >
          有缓存数据 {{ percentText(cacheCoverage) }} · {{ includeCacheWrite ? "计入缓存写入" : "默认算法" }}
        </button>
      </div>

      <div class="rounded-2xl border border-hairline bg-card px-5 py-4 shadow-soft transition-colors hover:border-hairline-strong">
        <div class="center-row gap-2 text-[13px] font-medium text-ink-2">
          <span class="size-2 shrink-0 rounded-full bg-dot"></span>
          对话轮次
        </div>
        <div class="mt-2.5 font-num text-[30px] font-semibold leading-none tracking-[-0.02em]">
          {{ formatFull(appState.homeMetrics.turnsTotal) }}
        </div>
        <div class="mt-3 font-num text-[12.5px] text-ink-2">
          有效 {{ formatFull(appState.homeMetrics.validTurnsTotal) }} · 异常 {{ formatFull(appState.homeMetrics.invalidTurnsTotal) }}
        </div>
      </div>

      <div class="rounded-2xl border border-hairline bg-card px-5 py-4 shadow-soft transition-colors hover:border-hairline-strong">
        <div class="center-row gap-2 text-[13px] font-medium text-ink-2">
          <span class="size-2 shrink-0 rounded-full bg-info"></span>
          Token 消耗
        </div>
        <div class="mt-2.5 font-num text-[30px] font-semibold leading-none tracking-[-0.02em]">
          {{ requestTokens.value }}<span class="ml-0.5 text-[16px] font-medium text-ink-3">{{ requestTokens.unit }}</span>
        </div>
        <div class="mt-3 font-num text-[12.5px] text-ink-2">Prompt {{ splitCompact(tokens.prompt).value }}{{ splitCompact(tokens.prompt).unit }}</div>
      </div>

      <div class="rounded-2xl border border-hairline bg-card px-5 py-4 shadow-soft transition-colors hover:border-hairline-strong">
        <div class="center-row gap-2 text-[13px] font-medium text-ink-2">
          <span class="size-2 shrink-0 rounded-full bg-cost"></span>
          预估费用
        </div>
        <div class="mt-2.5 font-num text-[30px] font-semibold leading-none tracking-[-0.02em] text-cost-ink">{{ formatUSD(cost.total) }}</div>
        <div class="mt-3 font-num text-[12.5px] text-ink-2">缓存省下 {{ formatUSD(cost.saved) }}</div>
        <!-- keep-all 让这句只在逗号处折行，不在窄卡里甩出单字；放不下时 anywhere 兜底 -->
        <div class="mt-1 text-[11.5px] leading-[1.5] text-ink-3 [word-break:keep-all] [overflow-wrap:anywhere]">按 Opus 单价粗估，不区分实际模型</div>
      </div>
    </div>
  </div>
</template>
