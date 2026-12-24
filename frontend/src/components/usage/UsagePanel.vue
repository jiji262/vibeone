<script setup>
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import FilterMenu from "@/components/usage/FilterMenu.vue";
import ModelBreakdown from "@/components/usage/ModelBreakdown.vue";
import RecentEvents from "@/components/usage/RecentEvents.vue";
import UsageBarChart from "@/components/usage/UsageBarChart.vue";
import UsageCacheCard from "@/components/usage/UsageCacheCard.vue";
import UsageDailyTable from "@/components/usage/UsageDailyTable.vue";
import UsageKpiGrid from "@/components/usage/UsageKpiGrid.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { CHART_MAX_DAYS, RANGE_OPTIONS, useUsageData } from "@/composables/useUsageData";
import { appState } from "@/state/appState";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted } from "vue";

const message = useMessage();
const usage = useUsageData();

// 口径说明拼成单个模板字面量，避免被 static-i18n-plugin 拆成「· 更新于」这种碎片翻译单元。
const scopeText = computed(() => (usage.updatedAtText.value
  ? `只统计 Grok Build 经本机代理的请求 · 更新于 ${usage.updatedAtText.value}`
  : "只统计 Grok Build 经本机代理的请求"));

async function handleRefresh() {
  await usage.refresh();
  message.success("已重新扫描本机记录");
}

async function handleToggleScope(value) {
  const result = await usage.toggleCacheScope(value);
  if (!result?.ok) {
    await showModal({ title: "保存失败", content: result?.error || "口径切换未能保存", showCancel: false });
  }
}

function handleCopyCSV() {
  const header = "date,provider_calls,turns,valid_turns,invalid_turns,input,output,cache_read,cache_write,total,est_cost_usd";
  const lines = usage.tableRows.value.map((day) => [
    day.date, day.providerCalls, day.turnsTotal, day.validTurnsTotal, day.invalidTurnsTotal,
    day.input, day.output, day.cacheRead, day.cacheWrite, day.total, day.cost.toFixed(4),
  ].join(","));
  copyTextToClipboard([header, ...lines].join("\n"));
  message.success(`已复制 ${lines.length} 行 CSV 到剪贴板`);
}

onMounted(() => {
  void usage.refresh();
});
</script>

<template>
  <div class="flex flex-col gap-5 [&>*]:shrink-0">
    <div class="flex flex-wrap items-center gap-3 rounded-2xl border border-hairline bg-card px-5 py-3.5 shadow-soft">
      <span class="text-[13px] text-ink-2">{{ scopeText }}</span>
      <div class="ml-auto flex flex-wrap items-center gap-2.5">
        <FilterMenu v-model="usage.modelFilter.value" label="模型" :options="usage.modelOptions.value" />
        <FilterMenu v-model="usage.providerFilter.value" label="渠道" :options="usage.providerOptions.value" />
        <SegmentedControl v-model="usage.activeRange.value" :options="RANGE_OPTIONS" aria-label="统计时间段" />
        <Button variant="secondary" size="sm" @click="handleCopyCSV">复制 CSV</Button>
        <Button variant="secondary" size="sm" :disabled="appState.homeMetricsLoading" @click="handleRefresh">
          <span class="icon-[mdi--refresh] text-[15px]" :class="{ 'atr-spin': appState.homeMetricsLoading }"></span>
        </Button>
      </div>
    </div>

    <div v-if="appState.homeMetricsError" class="rounded-xl border border-danger-edge bg-danger-surface px-4 py-3 text-[13.5px] text-danger-ink">
      {{ appState.homeMetricsError }}
    </div>
    <div v-if="usage.filtersActive.value" class="rounded-xl border border-hairline bg-well px-4 py-3 text-[13px] text-ink-2">
      筛选只作用于带模型归属的记录，轮次无法按模型拆分
    </div>

    <UsageKpiGrid :kpis="usage.kpis.value" />

    <div class="grid grid-cols-1 gap-5 lg:grid-cols-[1fr_356px]">
      <div class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
        <div class="flex flex-wrap items-center gap-3 border-b border-hairline bg-well/40 px-6 py-4">
          <span class="text-[15px] font-semibold">Token 构成 · 每日</span>
          <span v-if="usage.chartTruncated.value" class="font-num text-[12px] text-ink-3">只画最近 {{ CHART_MAX_DAYS }} 天</span>
          <span class="ml-auto flex gap-3.5 text-[12px] text-ink-2">
            <span class="center-row gap-1.5"><span class="size-[8px] rounded-full bg-chartCache"></span>缓存读取</span>
            <span class="center-row gap-1.5"><span class="size-[8px] rounded-full bg-chartIn"></span>输入</span>
            <span class="center-row gap-1.5"><span class="size-[8px] rounded-full bg-chartOut"></span>输出</span>
          </span>
        </div>
        <div class="flex flex-1 flex-col px-6 pb-5 pt-4">
          <UsageBarChart v-if="usage.chartDays.value.length" :days="usage.chartDays.value" />
          <div v-else class="flex flex-1 items-center justify-center py-12 text-[13.5px] text-ink-3">
            这个时间段还没有记录
          </div>
        </div>
      </div>

      <UsageCacheCard
        :hit-rate="usage.currentHitRate.value"
        :alt-hit-rate="usage.altHitRate.value"
        :tokens="usage.observedCacheTokens.value"
        :cache-metrics="usage.currentCache.value"
        :all-time-cache="appState.homeMetrics.cache"
        :cache-windows="usage.cacheWindows.value"
        :range-label="usage.rangeLabel.value"
        :include-cache-write="usage.includeCacheWrite.value"
        :filters-active="usage.filtersActive.value"
        @toggle-scope="handleToggleScope"
      />
    </div>

    <ModelBreakdown :models="usage.currentModels.value" />

    <RecentEvents :events="usage.currentEvents.value" />

    <UsageDailyTable
      :rows="usage.tableRows.value"
      :expanded-date="usage.expandedDate.value"
      :total-cost="usage.cost.value.total"
      :share-of="usage.shareOfTotal"
      @toggle-row="usage.toggleRow"
    />
  </div>
</template>
