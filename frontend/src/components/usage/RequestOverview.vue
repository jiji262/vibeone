<script setup>
import { computed } from "vue";
import { captureLevelLabel, formatDuration, formatTokens } from "@/state/usageFormat";

const props = defineProps({ detail: { type: Object, default: null } });
const request = computed(() => props.detail?.summary?.request || {});
const attempts = computed(() => Number(props.detail?.summary?.attempts || props.detail?.attempts?.length || 0));

function timeText(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString();
}

function durationSeconds() {
  const start = new Date(request.value.startedAt).getTime();
  const end = new Date(request.value.endedAt).getTime();
  return Number.isFinite(start) && Number.isFinite(end) ? Math.max(0, (end - start) / 1000) : null;
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="border-b border-edge-soft px-4 py-3">
      <h2 class="text-[14px] font-bold text-ink">逻辑请求概览</h2>
      <p class="mt-1 font-num text-[11px] text-ink-faint">一个逻辑请求始终计为 1；重试按 attempt 单独保留。</p>
    </div>
    <dl class="grid grid-cols-1 divide-y divide-edge-soft text-[12px] sm:grid-cols-2 sm:divide-x sm:divide-y-0">
      <div class="px-4 py-3"><dt class="text-ink-faint">逻辑请求 / Attempts</dt><dd class="mt-1 font-num text-ink">1 / {{ attempts }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">来源 / Provider</dt><dd class="mt-1 font-num text-ink">{{ request.sourceId || "—" }} / {{ request.provider || "—" }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">模型 / 状态</dt><dd class="mt-1 font-num text-ink">{{ request.model || "—" }} / {{ request.status || "—" }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">开始 / 时长</dt><dd class="mt-1 font-num text-ink">{{ timeText(request.startedAt) }} / {{ formatDuration(durationSeconds()) }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">捕获等级 / Attempts</dt><dd class="mt-1 font-num text-ink">{{ captureLevelLabel(request.captureLevel) }} / {{ attempts }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">输入 Token</dt><dd class="mt-1 font-num text-ink">{{ formatTokens(request.tokenUsage?.inputNonCached) }}</dd></div>
      <div class="px-4 py-3"><dt class="text-ink-faint">输出 Token</dt><dd class="mt-1 font-num text-ink">{{ formatTokens(request.tokenUsage?.outputNonReasoning) }}</dd></div>
    </dl>
  </section>
</template>
