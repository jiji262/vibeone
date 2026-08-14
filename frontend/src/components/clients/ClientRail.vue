<script setup>
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_IDS, CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone, formatActivityText } from "@/state/clientUiSelectors";
import { computed } from "vue";

const props = defineProps({
  compact: { type: Boolean, default: false },
  uiStatus: { type: Object, required: true },
  takeoverStatus: { type: Object, required: true },
  nowUnix: { type: Number, required: true },
  selectedClientId: { type: String, required: true },
});
const emit = defineEmits(["select"]);

const TONE_DOT_CLASS = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger", idle: "bg-dot" };
const TONE_TEXT_CLASS = { ok: "text-accent-ink", warn: "text-warn-ink", danger: "text-danger-ink", idle: "text-ink-3" };

function binding(clientID) {
  return appState.clients?.[clientID] ?? null;
}

function primaryProvider(clientID) {
  const target = binding(clientID);
  if (!target?.primaryProviderId) return null;
  return appState.providers.find((provider) => provider.id === target.primaryProviderId) ?? null;
}

function installed(clientID) {
  return Boolean(props.uiStatus?.[clientID]?.installed);
}

// subtitle:绑定后显示 Provider 显示名,未绑定显示「— 未绑定 —」(spec Phase0 §4 语义统一)。
function subtitle(clientID) {
  const provider = primaryProvider(clientID);
  return provider ? provider.displayName : "— 未绑定 —";
}

// protocolBadge:协议类型改图标角标,不再占用副标题(spec Phase0 §4)。
function protocolBadge(clientID) {
  return CLIENT_PROVIDER_TYPE[clientID] === "anthropic" ? "ANT" : "OAI";
}

function tone(clientID) {
  return clientStatusTone(binding(clientID), props.takeoverStatus?.[clientID]);
}

function statusText(clientID) {
  return clientStatusText(binding(clientID), installed(clientID), props.takeoverStatus?.[clientID]);
}

function activityTitle(clientID) {
  return formatActivityText(props.uiStatus?.[clientID]?.lastRelayRequestUnix, props.nowUnix);
}

const segmentOptions = computed(() =>
  CLIENT_IDS.map((clientID) => ({
    label: CLIENT_META[clientID].name,
    value: clientID,
    icon: CLIENT_META[clientID].icon,
  })),
);

function select(clientID) {
  if (clientID === props.selectedClientId) return;
  emit("select", clientID);
}
</script>

<template>
  <SegmentedControl
    v-if="compact"
    :model-value="selectedClientId"
    :options="segmentOptions"
    aria-label="选择客户端"
    @update:model-value="select"
  />
  <div v-else class="flex w-[232px] shrink-0 flex-col gap-1.5">
    <button
      v-for="clientID in CLIENT_IDS"
      :key="clientID"
      type="button"
      class="flex items-start gap-3 rounded-xl px-3 py-3 text-left transition-colors"
      :class="clientID === selectedClientId ? 'bg-card shadow-card' : 'hover:bg-card/60'"
      :title="activityTitle(clientID)"
      @click="select(clientID)"
    >
      <div class="relative grid size-[34px] shrink-0 place-items-center rounded-lg bg-chip">
        <span :class="CLIENT_META[clientID].icon" class="text-[16px]"></span>
        <span class="absolute -right-1.5 -top-1.5 rounded-badge bg-card px-1 font-num text-[8px] font-semibold leading-[12px] text-ink-3 shadow-card">
          {{ protocolBadge(clientID) }}
        </span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[14.5px] font-semibold">{{ CLIENT_META[clientID].name }}</div>
        <div class="mt-px truncate font-num text-[12px] text-ink-3">{{ subtitle(clientID) }}</div>
        <div class="mt-1 flex items-center gap-[5px]">
          <span class="size-[6px] shrink-0 rounded-full" :class="TONE_DOT_CLASS[tone(clientID)]"></span>
          <span class="truncate text-[12.5px] font-medium" :class="TONE_TEXT_CLASS[tone(clientID)]">
            {{ statusText(clientID) }}
          </span>
        </div>
      </div>
    </button>
  </div>
</template>
