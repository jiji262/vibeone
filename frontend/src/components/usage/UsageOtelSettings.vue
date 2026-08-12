<script setup>
import { computed } from "vue";
import Switch from "@/components/ui/Switch.vue";
import { formatFreshness, isObservedAgentHealth } from "@/state/usageFormat.js";

const props = defineProps({
  settings: { type: Object, default: () => ({ otelEnabled: true }) },
  health: { type: Object, default: () => ({}) },
  busy: { type: Boolean, default: false },
});
const emit = defineEmits(["change"]);
const enabled = computed(() => props.settings?.otelEnabled !== false);
const agentObserved = computed(() => isObservedAgentHealth(props.health));
const receiverText = computed(() => agentObserved.value ? (props.health?.agent?.receiverReady ? "已就绪" : "等待就绪") : "等待状态");
const fanoutText = computed(() => agentObserved.value ? (props.health?.agent?.fanoutDuplicateRisk ? "存在重复投递风险" : "无重复风险") : "等待状态");
const backlogText = computed(() => agentObserved.value ? String(props.health?.agent?.fanoutBacklog ?? 0) : "—");
const lastEventText = computed(() => agentObserved.value ? formatFreshness(props.health?.agent?.lastSuccessAt) : "—");
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <header class="border-b border-edge-soft px-4 py-3">
      <p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">02 · OTEL</p>
      <h2 class="mt-1 text-sm font-bold text-ink">OpenTelemetry</h2>
      <p class="mt-1 text-xs leading-5 text-ink-mute">默认开启本地 receiver；已有 exporter 通过 fan-out 保持原事件路径。</p>
    </header>
    <div class="px-4 py-3">
      <Switch :enabled="enabled" :busy="busy" label="启用本地 OTel receiver" description="仅更新 OTel 生命周期，不改写来源采集设置。" @change="emit('change', $event)" />
      <dl class="mt-3 grid gap-2 border-t border-edge-soft pt-3 text-xs">
        <div class="flex justify-between gap-3"><dt class="text-ink-mute">Receiver</dt><dd class="font-num text-ink">{{ receiverText }}</dd></div>
        <div class="flex justify-between gap-3"><dt class="text-ink-mute">Exporter fan-out</dt><dd class="font-num text-ink">{{ fanoutText }}</dd></div>
        <div class="flex justify-between gap-3"><dt class="text-ink-mute">待重试队列</dt><dd class="font-num text-ink">{{ backlogText }}</dd></div>
        <div class="flex justify-between gap-3"><dt class="text-ink-mute">最近事件</dt><dd class="font-num text-ink">{{ lastEventText }}</dd></div>
      </dl>
    </div>
  </section>
</template>
