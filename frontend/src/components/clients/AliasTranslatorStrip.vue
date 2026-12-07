<script setup>
// 「映射到底在干什么」这件事,由这条三格链路图讲,而不是靠一段帮助文案:
// 客户端说的名字 → 本机翻译成 → 实际发往。只有中间那一格会变,所以换渠道不用动客户端。
import { CLIENT_META } from "@/components/clients/clientMeta";
import { useMessage } from "@/composables/useMessage";
import { appState } from "@/state/appState";
import { CLIENT_CODEX, CLIENT_DEFAULT_TIER } from "@/state/clientBindings";
import { PROVENANCE_TONE, provenanceLabel } from "@/state/tierMapping";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  rows: { type: Array, required: true },
  live: { type: Boolean, default: false },
});

const message = useMessage();

const BADGE_CLASS = {
  ok: "border-accent bg-accent-tint text-accent-ink",
  warn: "border-warn bg-warn-tint text-warn-ink",
  danger: "border-danger-edge bg-danger-surface text-danger-ink",
};

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", configLabel: "" });
const row = computed(() => {
  const defaultTier = CLIENT_DEFAULT_TIER[props.clientId];
  return props.rows.find((item) => item.tier === defaultTier) || props.rows[0] || null;
});
const resolved = computed(() => Boolean(row.value && row.value.provenance !== "missing"));
const tone = computed(() => (row.value ? PROVENANCE_TONE[row.value.provenance] : "danger"));

const tierCaption = computed(() => {
  if (!row.value) return "";
  return props.clientId === CLIENT_CODEX ? "Codex 只有这一个" : `${row.value.label} 档 · 默认`;
});
const configCaption = computed(() => `写进 ${meta.value.configLabel}，装好后就不用再管`);
const bottomText = computed(() => `换渠道只改中间这一格，${meta.value.name} 那边零改动，也不用重启。`);

function handleCopyAlias() {
  if (!row.value) return;
  copyTextToClipboard(row.value.alias);
  message.success(`已复制 ${row.value.alias}`);
}
</script>

<template>
  <div v-if="row" class="rounded-2xl border border-hairline bg-well/55 px-6 py-5">
    <div class="flex flex-col items-stretch lg:flex-row lg:items-center">
      <!-- 格 1:客户端嘴里说的名字，永远不变 -->
      <div class="min-w-0 flex-1 rounded-xl border border-hairline bg-card px-4 py-3.5 shadow-soft">
        <div class="font-num text-[11px] font-medium tracking-[0.12em] text-ink-2">01 · 工具里的名字</div>
        <button
          type="button"
          class="mt-2 flex max-w-full items-center gap-2 font-num text-[15px] font-semibold text-ink transition-colors hover:text-accent-ink"
          title="点击复制"
          @click="handleCopyAlias"
        >
          <span class="truncate">{{ row.alias }}</span>
          <span class="icon-[mdi--content-copy] shrink-0 text-[12px] text-accent-ink"></span>
        </button>
        <div class="mt-1 text-[12px] text-ink-3">{{ tierCaption }}</div>
        <div class="mt-2 border-t border-hairline pt-2 text-[11.5px] leading-[1.5] text-ink-3">{{ configCaption }}</div>
      </div>

      <div class="flex shrink-0 flex-col items-center gap-[6px] py-2 lg:w-[44px] lg:py-0">
        <span class="atr-wire hidden w-full lg:block" :class="{ 'atr-wire-live': live && resolved }"></span>
        <span class="atr-wire-v h-5 lg:hidden" :class="{ 'atr-wire-live': live && resolved }"></span>
      </div>

      <!-- 格 2:全条唯一会变的一格，用均匀 1px 语义边与柔和底色强调 -->
      <div
        class="min-w-0 flex-[1.2] rounded-xl border px-4 py-3.5 shadow-soft transition-colors"
        :class="resolved
          ? 'border-accent/45 bg-accent-sel'
          : 'border-danger-edge bg-danger-surface/50'"
      >
        <div class="center-row gap-1.5 font-num text-[11px] font-medium tracking-[0.12em]" :class="resolved ? 'text-accent-ink' : 'text-danger-ink'">
          <span class="size-1.5 shrink-0 rounded-full" :class="resolved ? 'bg-accent' : 'bg-danger'"></span>
          <span>02 · 本机翻译成</span>
        </div>
        <div class="mt-2 truncate font-num text-[15px] font-semibold" :title="row.modelId">
          {{ resolved ? row.modelId : "还没对上模型" }}
        </div>
        <span class="mt-1.5 inline-block rounded-badge border px-2 py-[1px] font-num text-[10.5px] font-medium" :class="BADGE_CLASS[tone]">
          {{ provenanceLabel(row.provenance, row.tier) }}
        </span>
        <div class="mt-2 border-t border-hairline pt-2 text-[11.5px] leading-[1.5]" :class="resolved ? 'text-accent-ink' : 'text-danger-ink'">
          只有这一格会变
        </div>
      </div>

      <div class="flex shrink-0 flex-col items-center gap-[6px] py-2 lg:w-[44px] lg:py-0">
        <span class="atr-wire hidden w-full lg:block" :class="{ 'atr-wire-live': live && resolved }"></span>
        <span class="atr-wire-v h-5 lg:hidden" :class="{ 'atr-wire-live': live && resolved }"></span>
      </div>

      <!-- 格 3:你自己的渠道 -->
      <div class="min-w-0 flex-1 rounded-xl border border-hairline bg-card px-4 py-3.5 shadow-soft">
        <div class="font-num text-[11px] font-medium tracking-[0.12em] text-ink-3">03 · 实际发往</div>
        <div class="mt-2 truncate text-[15px] font-semibold">{{ resolved ? row.providerName : "—" }}</div>
        <div class="mt-1 truncate font-num text-[12px] text-ink-3">{{ row.providerHost }}</div>
        <div class="mt-2 border-t border-hairline pt-2 text-[11.5px] leading-[1.5] text-ink-3">你的渠道，随时可换</div>
      </div>
    </div>

    <p class="mt-3.5 text-[12.5px] leading-[1.65] text-ink-2">{{ bottomText }}</p>
  </div>
</template>
