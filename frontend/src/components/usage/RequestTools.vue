<script setup>
import { computed } from "vue";
import { captureLevelLabel } from "@/state/usageFormat";

const props = defineProps({ detail: { type: Object, default: null } });
const tools = computed(() => (props.detail?.events || []).filter((event) => /tool|function/i.test(event.type || "")));

function timeText(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleTimeString();
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="border-b border-edge-soft px-4 py-3"><h2 class="text-[14px] font-bold text-ink">工具调用</h2></div>
    <div v-if="tools.length" class="divide-y divide-edge-soft">
      <div v-for="event in tools" :key="event.id" class="grid grid-cols-[80px_1fr_auto] gap-3 px-4 py-3 text-[12px]">
        <span class="font-num text-ink-faint">{{ timeText(event.at) }}</span>
        <span class="min-w-0 font-num text-ink">{{ event.type }}</span>
        <span class="text-ink-mute">{{ captureLevelLabel(event.captureLevel) }}</span>
      </div>
    </div>
    <p v-else class="px-4 py-6 text-[12px] text-ink-mute">没有已捕获的工具调用事件。</p>
  </section>
</template>
