<script setup>
import Switch from "@/components/ui/Switch.vue";
import Tooltip from "@/components/ui/Tooltip.vue";
import { cacheCoverageForScope, cacheRateForScope } from "@/state/cacheMetrics";
import { formatCompact, formatFull, formatPercent } from "@/state/usageMetrics";
import { computed } from "vue";

const props = defineProps({
  hitRate: { type: Number, default: null },
  altHitRate: { type: Number, default: null },
  tokens: { type: Object, required: true },
  cacheMetrics: { type: Object, required: true },
  allTimeCache: { type: Object, required: true },
  cacheWindows: { type: Object, required: true },
  rangeLabel: { type: String, default: "" },
  includeCacheWrite: { type: Boolean, default: false },
  filtersActive: { type: Boolean, default: false },
});
const emit = defineEmits(["toggle-scope"]);

function callsForScope(cache) {
  return props.includeCacheWrite ? cache?.completeObservedCalls || 0 : cache?.observedCalls || 0;
}

function totalCalls(cache, fallback = 0) {
  const readTotal = (cache?.observedCalls || 0) + (cache?.unknownCalls || 0);
  const writeTotal = (cache?.writeObservedCalls || 0) + (cache?.writeUnknownCalls || 0);
  return Math.max(readTotal, writeTotal, fallback || 0);
}

function windowRow(label, window, cache = window?.cache || {}) {
  return {
    label,
    hitRate: cacheRateForScope(cache, props.includeCacheWrite),
    coverage: cacheCoverageForScope(cache, props.includeCacheWrite),
    observedCalls: callsForScope(cache),
    providerCalls: totalCalls(cache, window?.providerCalls),
  };
}

function percentText(value, digits = 1) {
  const formatted = formatPercent(value, digits);
  return formatted === "—" ? formatted : `${formatted}%`;
}

const windowRows = computed(() => {
  const lastNLabel = props.cacheWindows.lastNLimit > 0
    ? `最近 ${props.cacheWindows.lastNLimit} 次`
    : "最近调用";
  return [
    windowRow("最近 24 小时", props.cacheWindows.last24Hours),
    windowRow("最近 7 天", props.cacheWindows.last7Days),
    windowRow(lastNLabel, props.cacheWindows.lastN),
    windowRow("历史累计", null, props.allTimeCache),
  ];
});

const readCalls = computed(() => ({
  observed: props.cacheMetrics.observedCalls || 0,
  total: (props.cacheMetrics.observedCalls || 0) + (props.cacheMetrics.unknownCalls || 0),
}));
const writeCalls = computed(() => ({
  observed: props.cacheMetrics.writeObservedCalls || 0,
  total: (props.cacheMetrics.writeObservedCalls || 0) + (props.cacheMetrics.writeUnknownCalls || 0),
}));
// 整句拼成单个模板字面量,i18n 才会抽出一条带两个占位符的完整翻译单元。
const legacyCacheText = computed(() =>
  `早期版本记录的命中率约 ${percentText(props.allTimeCache.legacyHitRate)}（${formatFull(props.allTimeCache.legacyUnknownCalls)} 次，仅供参考）`);
</script>

<template>
  <div class="flex flex-col rounded-3xl bg-card px-6 pb-[18px] pt-5 shadow-card">
    <div class="center-row gap-2 text-[15px] font-semibold">
      缓存命中率
      <span class="font-num text-[11.5px] font-medium tracking-[0.1em] text-ink-3">{{ rangeLabel }}</span>
      <Tooltip content="命中率只统计渠道报告了缓存读取的请求；渠道没有报告缓存数据的请求，不计入命中率。打开开关后，只统计缓存读取与写入都有报告的请求。" />
    </div>

    <div class="mt-4 flex items-center gap-5">
      <span
        class="grid size-[108px] shrink-0 place-items-center rounded-full"
        :style="{ background: `conic-gradient(rgb(var(--atr-cache)) 0 ${(hitRate || 0) * 100}%, rgb(var(--atr-track)) ${(hitRate || 0) * 100}% 100%)` }"
      >
        <span class="grid size-[82px] place-items-center rounded-full bg-card">
          <span class="whitespace-nowrap font-num text-[23px] font-medium tracking-[-0.02em]">
            {{ percentText(hitRate) }}
          </span>
        </span>
      </span>
      <div class="grid min-w-0 flex-1 grid-cols-2 gap-3">
        <span class="flex flex-col gap-0.5">
          <span class="text-[12.5px] text-ink-2">已报告的缓存读取</span>
          <span class="font-num text-[15px] font-medium">{{ formatCompact(tokens.cacheRead) }}</span>
        </span>
        <span class="flex flex-col gap-0.5">
          <span class="text-[12.5px] text-ink-2">已报告的非缓存输入</span>
          <span class="font-num text-[15px] font-medium">{{ formatCompact(tokens.input) }}</span>
        </span>
        <span v-if="includeCacheWrite" class="col-span-2 flex items-baseline justify-between gap-2 text-[12.5px] text-ink-2">
          <span>已报告的缓存写入</span>
          <span class="font-num font-medium text-ink-1">{{ formatCompact(tokens.cacheWrite) }}</span>
        </span>
      </div>
    </div>

    <div class="mt-4 grid grid-cols-2 gap-2 rounded-xl bg-well p-3">
      <div class="min-w-0">
        <div class="flex items-baseline justify-between gap-2 text-[12px] text-ink-2">
          <span>报告了缓存读取的请求</span>
          <span class="font-num font-medium text-ink-1">{{ percentText(cacheMetrics.coverage) }}</span>
        </div>
        <div class="mt-1 font-num text-[11px] text-ink-3">
          {{ formatFull(readCalls.observed) }} / {{ formatFull(readCalls.total) }} 次
        </div>
      </div>
      <div class="min-w-0 border-l border-hairline pl-3">
        <div class="flex items-baseline justify-between gap-2 text-[12px] text-ink-2">
          <span>报告了缓存写入的请求</span>
          <span class="font-num font-medium text-ink-1">{{ percentText(cacheMetrics.writeCoverage) }}</span>
        </div>
        <div class="mt-1 font-num text-[11px] text-ink-3">
          {{ formatFull(writeCalls.observed) }} / {{ formatFull(writeCalls.total) }} 次
        </div>
      </div>
    </div>

    <div class="mt-4 border-t border-hairline pt-3.5">
      <div class="flex items-center justify-between gap-2 text-[12px] text-ink-3">
        <span>标准窗口</span>
        <span v-if="filtersActive">按全部渠道统计</span>
      </div>
      <div class="mt-2 grid grid-cols-2 gap-2">
        <div v-for="row in windowRows" :key="row.label" class="rounded-xl border border-hairline px-3 py-2.5">
          <div class="text-[11.5px] text-ink-2">{{ row.label }}</div>
          <div class="mt-1 flex items-baseline justify-between gap-2">
            <span class="font-num text-[16px] font-medium">{{ percentText(row.hitRate) }}</span>
            <span class="font-num text-[10.5px] text-ink-3">{{ percentText(row.coverage, 0) }} 有缓存数据</span>
          </div>
          <div class="mt-0.5 font-num text-[10.5px] text-ink-3">
            {{ formatFull(row.observedCalls) }} / {{ formatFull(row.providerCalls) }} 次
          </div>
        </div>
      </div>
    </div>

    <div v-if="allTimeCache.legacyHitRate !== null" class="mt-3 rounded-xl bg-well px-3 py-2 text-[11.5px] leading-[1.45] text-ink-2">
      {{ legacyCacheText }}
    </div>

    <div class="mt-auto flex items-center gap-3 pt-3.5">
      <Switch bare compact label="命中率计入缓存写入" :enabled="includeCacheWrite" @change="(next) => emit('toggle-scope', next)" />
      <span class="text-[13px] leading-[1.45] text-ink-2">
        命中率计入缓存写入<br />
        <span class="text-ink-3">切换后为 {{ percentText(altHitRate) }}</span>
      </span>
    </div>
  </div>
</template>
