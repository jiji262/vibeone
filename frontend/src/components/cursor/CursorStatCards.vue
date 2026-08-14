<script setup>
import Tooltip from "@/components/ui/Tooltip.vue";
import { showModal } from "@/composables/useModal";
import { appState, saveIncludeCacheWriteInHitRate } from "@/state/appState";
import {
  cacheHitRates,
  deriveTokens,
  estimateCost,
  formatFull,
  formatPercent,
  formatUSD,
  splitCompact,
} from "@/state/usageMetrics";
import { computed } from "vue";

const tokens = computed(() => deriveTokens(appState.homeMetrics));
const hitRates = computed(() => cacheHitRates(tokens.value));
const includeCacheWrite = computed(() => appState.includeCacheWriteInHitRate);
const cacheHitRate = computed(() => (includeCacheWrite.value ? hitRates.value.withWrite : hitRates.value.default));
const cost = computed(() => estimateCost(tokens.value));
const requestTokens = computed(() => splitCompact(tokens.value.request));

const cacheTooltip = computed(() => [
  `当前口径：${includeCacheWrite.value ? "计入缓存创建" : "默认口径"}`,
  `公式：缓存读取 /（缓存读取 +${includeCacheWrite.value ? " 缓存创建 +" : ""} 非缓存输入）`,
  `默认 ${formatPercent(hitRates.value.default, 2)}% · 计入创建 ${formatPercent(hitRates.value.withWrite, 2)}%`,
].join("\n"));

async function handleToggleCacheScope() {
  const result = await saveIncludeCacheWriteInHitRate(!includeCacheWrite.value);
  if (!result?.ok) {
    await showModal({ title: "保存失败", content: String(result?.error || "口径切换未能保存"), showCancel: false });
  }
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="center-row gap-2">
      <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">累计 · 仅 Cursor 流量</span>
      <span class="h-px flex-1 bg-hairline"></span>
    </div>

    <div class="grid grid-cols-2 gap-4 lg:grid-cols-[1.2fr_1fr_1fr_1fr]">
      <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
        <div class="center-row gap-1.5 text-[14px] text-ink-2">
          缓存命中率<Tooltip :content="cacheTooltip" />
        </div>
        <div class="mt-2.5 font-num text-[42px] font-medium leading-none tracking-[-0.03em] text-accent-ink">
          {{ formatPercent(cacheHitRate) }}<span class="text-[22px]">%</span>
        </div>
        <div class="mt-3 h-[5px] overflow-hidden rounded-full bg-track-2">
          <span class="block h-full rounded-full bg-accent transition-[width] duration-300" :style="{ width: `${(cacheHitRate || 0) * 100}%` }"></span>
        </div>
        <button type="button" class="mt-2 text-[13px] text-ink-3 transition-colors hover:text-accent-ink" @click="handleToggleCacheScope">
          累计 · {{ includeCacheWrite ? "计入缓存创建" : "默认口径" }}
        </button>
      </div>

      <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
        <div class="text-[14px] text-ink-2">对话轮次</div>
        <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">
          {{ formatFull(appState.homeMetrics.turnsTotal) }}
        </div>
        <div class="mt-2.5 text-[13.5px] text-ink-2">
          有效 {{ formatFull(appState.homeMetrics.validTurnsTotal) }} · 异常 {{ formatFull(appState.homeMetrics.invalidTurnsTotal) }}
        </div>
      </div>

      <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
        <div class="text-[14px] text-ink-2">Token 消耗</div>
        <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">
          {{ requestTokens.value }}<span class="text-[17px] text-ink-3">{{ requestTokens.unit }}</span>
        </div>
        <div class="mt-2.5 text-[13.5px] text-ink-2">Prompt {{ splitCompact(tokens.prompt).value }}{{ splitCompact(tokens.prompt).unit }}</div>
      </div>

      <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
        <div class="text-[14px] text-ink-2">按 Opus 价格估算</div>
        <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">{{ formatUSD(cost.total) }}</div>
        <div class="mt-2.5 text-[13.5px] text-ink-2">缓存省下 {{ formatUSD(cost.saved) }}</div>
      </div>
    </div>
  </div>
</template>
