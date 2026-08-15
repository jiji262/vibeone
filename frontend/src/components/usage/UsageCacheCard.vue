<script setup>
import Switch from "@/components/ui/Switch.vue";
import Tooltip from "@/components/ui/Tooltip.vue";
import { formatCompact, formatPercent } from "@/state/usageMetrics";

defineProps({
  hitRate: { type: Number, default: null },
  altHitRate: { type: Number, default: null },
  tokens: { type: Object, required: true },
  rangeLabel: { type: String, default: "" },
  includeCacheWrite: { type: Boolean, default: false },
});
const emit = defineEmits(["toggle-scope"]);
</script>

<template>
  <div class="flex flex-col rounded-3xl bg-card px-6 pb-[18px] pt-5 shadow-card">
    <div class="center-row gap-2 text-[15px] font-semibold">
      缓存命中率
      <span class="font-num text-[11.5px] font-medium tracking-[0.1em] text-ink-3">{{ rangeLabel }}</span>
      <Tooltip content="缓存读取 /（缓存读取 + 非缓存输入）。打开右下角开关会把缓存创建也计入分母。Cursor 页顶部那张卡是「累计」口径，时间段不同数值自然不同。" />
    </div>
    <div class="mt-4 flex items-center gap-5">
      <span
        class="grid size-[108px] shrink-0 place-items-center rounded-full"
        :style="{ background: `conic-gradient(rgb(var(--atr-accent)) 0 ${(hitRate || 0) * 100}%, rgb(var(--atr-track)) ${(hitRate || 0) * 100}% 100%)` }"
      >
        <span class="grid size-[82px] place-items-center rounded-full bg-card">
          <span class="whitespace-nowrap font-num text-[23px] font-medium tracking-[-0.02em]">
            {{ formatPercent(hitRate) }}<span class="text-[12px] text-ink-3">%</span>
          </span>
        </span>
      </span>
      <div class="flex min-w-0 flex-col gap-2.5">
        <span class="flex flex-col gap-0.5">
          <span class="text-[12.5px] text-ink-2">缓存读取</span>
          <span class="font-num text-[15px] font-medium">{{ formatCompact(tokens.cacheRead) }}</span>
        </span>
        <span class="flex flex-col gap-0.5">
          <span class="text-[12.5px] text-ink-2">非缓存输入</span>
          <span class="font-num text-[15px] font-medium">{{ formatCompact(tokens.input) }}</span>
        </span>
      </div>
    </div>
    <div class="mt-auto flex items-center gap-3 pt-3.5">
      <Switch bare compact label="把缓存创建计入分母" :enabled="includeCacheWrite" @change="(next) => emit('toggle-scope', next)" />
      <span class="text-[13px] leading-[1.45] text-ink-2">
        把缓存创建计入分母<br />
        <span class="text-ink-3">口径切换后为 {{ formatPercent(altHitRate) }}%</span>
      </span>
    </div>
  </div>
</template>
