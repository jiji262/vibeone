<script setup>
import { computed } from "vue";
import { captureLevelLabel } from "@/state/usageFormat";

const props = defineProps({ detail: { type: Object, default: null } });
const events = computed(() => (props.detail?.events || []).filter((event) => /stream|sse|websocket|ws|chunk|delta/i.test(event.type || "")));

function timeText(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString();
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="border-b border-edge-soft px-4 py-3">
      <h2 class="text-[14px] font-bold text-ink">流事件</h2>
      <p class="mt-1 text-[11px] text-ink-faint">仅列出 SSE / WebSocket / 流式事件索引，不读取帧正文。</p>
    </div>
    <div v-if="events.length" class="divide-y divide-edge-soft">
      <div v-for="event in events" :key="event.id" class="grid grid-cols-[1fr_auto] gap-3 px-4 py-3 text-[12px]">
        <span><span class="font-num text-ink">{{ event.sequence }} · {{ event.type }}</span><span class="ml-3 font-num text-ink-faint">{{ timeText(event.at) }}</span></span>
        <span class="text-ink-mute">{{ captureLevelLabel(event.captureLevel) }}</span>
      </div>
    </div>
    <p v-else class="px-4 py-6 text-[12px] text-ink-mute">没有已捕获的流事件。</p>
  </section>
</template>
