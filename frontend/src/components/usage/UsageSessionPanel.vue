<script setup>
import { computed } from "vue";
import { captureLevelLabel, formatDuration, formatTokens } from "../../state/usageFormat.js";
import { sessionRow } from "./usageRows.js";

const props = defineProps({
  detail: { type: Object, default: null },
  loading: { type: Boolean, default: false },
  error: { type: String, default: "" },
});
const emit = defineEmits(["close", "retry", "navigate-session", "navigate-request"]);

const summary = computed(() => props.detail?.summary ?? props.detail ?? null);
const row = computed(() => summary.value ? sessionRow(summary.value) : null);
const events = computed(() => Array.isArray(props.detail?.events) ? props.detail.events : []);
const requests = computed(() => Array.isArray(props.detail?.requests) ? props.detail.requests : []);
const children = computed(() => {
  const value = props.detail?.children ?? props.detail?.childSessionIds ?? props.detail?.childSessionIDs ?? [];
  return Array.isArray(value) ? value.filter((item) => typeof item === "string") : [];
});
const sessionOnly = computed(() => row.value?.captureLevel === "session_only");
const toolEvents = computed(() => events.value.filter((event) => String(event?.type || "").includes("tool")));

function time(value) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString();
}
</script>

<template>
  <aside class="border border-edge bg-surface shadow-print" aria-label="Session 明细">
    <div class="flex items-center justify-between border-b border-edge px-3 py-2">
      <div class="min-w-0">
        <p class="font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">SESSION DRILL-DOWN</p>
        <p class="truncate font-num text-xs text-ink">{{ row?.nativeID || row?.id || "—" }}</p>
      </div>
      <button type="button" class="border border-edge px-2 py-1 text-xs hover:bg-surface-hover" @click="emit('close')">关闭</button>
    </div>

    <div v-if="loading" class="px-3 py-4 text-sm text-ink-mute">正在读取会话明细…</div>
    <div v-else-if="error" class="flex items-center justify-between gap-3 px-3 py-4 text-sm text-danger">
      <span>{{ error }}</span><button type="button" class="border border-danger-edge px-2 py-1 text-xs" @click="emit('retry')">重试</button>
    </div>
    <div v-else-if="row" class="space-y-3 p-3">
      <div class="grid grid-cols-2 gap-px border border-edge bg-edge text-xs">
        <div class="bg-surface p-2"><span class="block text-ink-faint">项目</span>{{ row.project || "—" }}</div>
        <div class="bg-surface p-2"><span class="block text-ink-faint">采集</span>{{ captureLevelLabel(row.captureLevel) }}</div>
        <div class="bg-surface p-2"><span class="block text-ink-faint">消息</span>{{ summary?.session?.messageCount ?? "—" }}</div>
        <div class="bg-surface p-2"><span class="block text-ink-faint">工具事件</span>{{ toolEvents.length }}</div>
        <div class="bg-surface p-2"><span class="block text-ink-faint">活跃时长</span>{{ formatDuration(row.activeSeconds) }}</div>
        <div class="bg-surface p-2"><span class="block text-ink-faint">Token</span>{{ formatTokens(row.tokens) }}</div>
      </div>

      <section v-if="row.parentID || children.length" class="space-y-1 text-xs">
        <p class="font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">PARENT / CHILD</p>
        <button v-if="row.parentID" type="button" class="block text-left font-num text-brand hover:underline" @click="emit('navigate-session', row.parentID)">
          ← {{ row.parentID }}
        </button>
        <button v-for="child in children" :key="child" type="button" class="block text-left font-num text-brand hover:underline" @click="emit('navigate-session', child)">
          → {{ child }}
        </button>
      </section>

      <section class="space-y-1 text-xs">
        <p class="font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">TIMELINE</p>
        <p v-if="!events.length" class="text-ink-mute">没有可显示的事件。</p>
        <div v-for="event in events" :key="event.id" class="flex gap-2 border-l-2 border-edge pl-2">
          <span class="w-[120px] shrink-0 font-num text-[10px] text-ink-faint">{{ time(event.at) }}</span>
          <span class="font-num">{{ event.type || "event" }}</span>
        </div>
      </section>

      <section v-if="sessionOnly" class="border border-warn-edge bg-warn-tint p-2 text-xs text-ink">
        此历史记录仅包含会话层数据，不含请求明细。
      </section>
      <section v-else class="space-y-1 text-xs">
        <p class="font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">REQUESTS</p>
        <p v-if="!requests.length" class="text-ink-mute">没有关联请求。</p>
        <button
          v-for="request in requests"
          :key="request.request?.id || request.id"
          type="button"
          class="block font-num text-brand hover:underline"
          @click="emit('navigate-request', request.request?.id || request.id)"
        >
          {{ request.request?.id || request.id }}
        </button>
      </section>
    </div>
  </aside>
</template>
