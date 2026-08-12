<script setup>
import { computed } from "vue";
import { captureLevelLabel } from "@/state/usageFormat";

const props = defineProps({ detail: { type: Object, default: null } });
const conversationEvents = computed(() => (props.detail?.events || []).filter((event) => /message|prompt|response|input|output|conversation/i.test(event.type || "")));

function timeText(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleTimeString();
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="border-b border-edge-soft px-4 py-3">
      <h2 class="text-[14px] font-bold text-ink">对话证据</h2>
      <p class="mt-1 text-[11px] text-ink-faint">此处仅显示详情已返回的对话事件；正文不会提前读取原始工件。</p>
    </div>
    <div v-if="conversationEvents.length" class="divide-y divide-edge-soft">
      <div v-for="event in conversationEvents" :key="event.id" class="flex gap-3 px-4 py-3 text-[12px]">
        <span class="w-[72px] shrink-0 font-num text-ink-faint">{{ timeText(event.at) }}</span>
        <span class="min-w-0 flex-1 font-num text-ink">{{ event.type }}</span>
        <span class="shrink-0 text-ink-mute">{{ captureLevelLabel(event.captureLevel) }}</span>
      </div>
    </div>
    <p v-else class="px-4 py-6 text-[12px] leading-5 text-ink-mute">当前详情没有可显示的对话事件；可在“原始数据”标签按需查看已捕获的本地证据。</p>
  </section>
</template>
