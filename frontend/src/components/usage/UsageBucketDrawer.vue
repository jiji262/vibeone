<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { bucketKnownText, createBucketLoader, emptyBucketResult } from "@/state/usageDashboard.js";

const props = defineProps({
  open: { type: Boolean, default: false },
  query: { type: Object, required: true },
  bucket: { type: Object, default: null },
  api: { type: Object, required: true },
});
const emit = defineEmits(["close", "open-session", "open-request"]);
const result = ref(emptyBucketResult());
const loading = ref(false);
const generation = ref(0);
const panel = ref(null);
const closeButton = ref(null);
let returnFocus = null;

function bucketLabel() {
  return props.bucket?.bucketStartUTC || props.bucket?.startAt || "未知时间窗";
}

function coverage() {
  const value = props.bucket?.priceCoverage || {};
  const priced = Number(value.pricedAttempts);
  const total = Number(value.totalAttempts);
  return Number.isFinite(priced) && Number.isFinite(total) && total > 0 ? `价格覆盖 ${priced}/${total}` : "价格覆盖未知";
}

function knownText() {
  return bucketKnownText(props.bucket);
}

function itemID(item) {
  return item?.id || item?.summary?.session?.id || item?.session?.id || item?.summary?.request?.id || item?.request?.id || "未知 identity";
}

function itemMeta(item) {
  const fact = item?.summary?.session || item?.session || item?.summary?.request || item?.request || item || {};
  const model = fact.model || fact.primaryModel || fact.models?.[0] || item?.model;
  return [fact.sourceId || fact.sourceTool || item?.sourceId, fact.project || item?.project, model].filter(Boolean).join(" · ") || "未标记来源";
}

async function load() {
  if (!props.open || !props.bucket) return;
  const current = ++generation.value;
  result.value = emptyBucketResult();
  loading.value = true;
  try {
    const next = await createBucketLoader(props.api).load(props.query, props.bucket);
    if (generation.value === current) result.value = next;
  } finally {
    if (generation.value === current) loading.value = false;
  }
}

watch(() => [props.open, props.query, props.bucket], load, { deep: true, immediate: true });

function focusTargets() {
  return [...(panel.value?.querySelectorAll("button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex='-1'])") || [])];
}

function restoreFocus() {
  const target = returnFocus;
  returnFocus = null;
  if (target?.focus) nextTick(() => target.focus());
}

function focusDialog(open) {
  if (!open) return restoreFocus();
  returnFocus = typeof document === "undefined" ? null : document.activeElement;
  nextTick(() => closeButton.value?.focus());
}

function closeDrawer() {
  emit("close");
}

function trapFocus(event) {
  if (event.key === "Escape") { event.preventDefault(); closeDrawer(); return; }
  if (event.key !== "Tab") return;
  const targets = focusTargets();
  if (!targets.length) { event.preventDefault(); return; }
  const first = targets[0];
  const last = targets[targets.length - 1];
  if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
  if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
}

watch(() => props.open, focusDialog, { flush: "post", immediate: true });
onBeforeUnmount(() => { generation.value += 1; restoreFocus(); });

const hasGaps = computed(() => result.value.gaps.length > 0);
</script>

<template>
  <div v-if="open" class="fixed inset-0 z-9999 flex justify-end bg-surface-base/80">
    <aside ref="panel" tabindex="-1" class="flex h-full w-full max-w-[620px] flex-col border-l border-edge-strong bg-surface shadow-sheet" role="dialog" aria-modal="true" aria-label="用量时间窗明细" @keydown="trapFocus">
      <header class="flex items-start justify-between gap-4 border-b border-edge-strong p-4">
        <div>
          <div class="font-num text-[10px] font-bold tracking-[0.14em] text-ink-faint">BUCKET DRILLDOWN</div>
          <h2 class="mt-1 font-num text-sm font-bold text-ink">{{ bucketLabel() }}</h2>
          <p class="mt-1 text-xs text-ink-mute">{{ coverage() }} · {{ knownText() }} · {{ bucket?.timezone || query.timezone }} · {{ bucket?.aggregationVersion || "version unknown" }}</p>
        </div>
        <button ref="closeButton" type="button" class="border border-edge px-2 py-1 text-xs text-ink-mute hover:border-edge-ink hover:text-ink" @click="closeDrawer">关闭</button>
      </header>

      <div class="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
        <div v-if="hasGaps" class="border border-warn-edge bg-warn-tint px-3 py-2 text-xs text-ink-mute">
          <div class="font-bold text-warn">采集缺口</div>
          <div v-for="gap in result.gaps" :key="JSON.stringify(gap)" class="mt-1 font-num">{{ gap.sourceId || gap.sourceID || gap.source || "unknown" }} · {{ gap.reason || gap.message || "缺少完整数据" }}</div>
        </div>
        <div v-if="loading" class="border border-edge bg-surface-side px-3 py-2 text-xs text-ink-mute">正在并发加载 Sessions 与 Requests...</div>

        <section class="border border-edge-strong bg-surface-base">
          <div class="flex items-center justify-between border-b border-edge px-3 py-2"><h3 class="font-num text-[11px] font-bold tracking-[0.1em]">SESSIONS</h3><span class="text-xs text-ink-faint">{{ result.sessions.items.length }}</span></div>
          <p v-if="result.sessions.error" class="m-3 border border-danger-edge bg-danger-tint px-2 py-1.5 text-xs text-danger-soft">Sessions 加载失败：{{ result.sessions.error }}</p>
          <button v-for="item in result.sessions.items" :key="itemID(item)" type="button" class="flex w-full items-center gap-3 border-b border-edge-soft px-3 py-2 text-left hover:bg-surface-hover" @click="emit('open-session', itemID(item))"><span class="min-w-0 flex-1 truncate font-num text-xs text-ink">{{ itemID(item) }}</span><span class="text-xs text-ink-mute">{{ itemMeta(item) }}</span></button>
          <p v-if="!loading && !result.sessions.error && !result.sessions.items.length" class="p-3 text-xs text-ink-faint">这个时间窗没有 Session 事实。</p>
        </section>

        <section class="border border-edge-strong bg-surface-base">
          <div class="flex items-center justify-between border-b border-edge px-3 py-2"><h3 class="font-num text-[11px] font-bold tracking-[0.1em]">REQUESTS</h3><span class="text-xs text-ink-faint">{{ result.requests.items.length }}</span></div>
          <p v-if="result.requests.error" class="m-3 border border-danger-edge bg-danger-tint px-2 py-1.5 text-xs text-danger-soft">Requests 加载失败：{{ result.requests.error }}</p>
          <button v-for="item in result.requests.items" :key="itemID(item)" type="button" class="flex w-full items-center gap-3 border-b border-edge-soft px-3 py-2 text-left hover:bg-surface-hover" @click="emit('open-request', itemID(item))"><span class="min-w-0 flex-1 truncate font-num text-xs text-ink">{{ itemID(item) }}</span><span class="text-xs text-ink-mute">{{ itemMeta(item) }}</span></button>
          <p v-if="!loading && !result.requests.error && !result.requests.items.length" class="p-3 text-xs text-ink-faint">这个时间窗没有 Request 事实。</p>
        </section>
      </div>
      <footer class="border-t border-edge p-3 text-right"><button type="button" class="border border-edge px-3 py-1.5 text-xs font-semibold text-ink-mute hover:border-edge-ink hover:text-ink" :disabled="loading" @click="load">重新加载</button></footer>
    </aside>
  </div>
</template>
