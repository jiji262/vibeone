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

const TONE_DOT_CLASS = { ok: "bg-ok", warn: "bg-warn", danger: "bg-danger", idle: "bg-edge-strong" };
const TONE_TEXT_CLASS = { ok: "text-ok", warn: "text-warn", danger: "text-danger-soft", idle: "text-ink-faint" };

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
  <div v-else class="flex w-[208px] shrink-0 flex-col gap-2">
    <button
      v-for="clientID in CLIENT_IDS"
      :key="clientID"
      type="button"
      class="flex items-start gap-2.5 border-l-[3px] px-2.5 py-2.5 text-left transition-colors"
      :class="clientID === selectedClientId ? 'border-brand bg-brand-tint' : 'border-transparent hover:bg-surface-hover'"
      :title="activityTitle(clientID)"
      @click="select(clientID)"
    >
      <div class="relative grid size-[30px] shrink-0 place-items-center border border-edge bg-surface-base">
        <span :class="CLIENT_META[clientID].icon" class="text-[14px]"></span>
        <span class="absolute -right-1 -top-1 border border-edge-strong bg-surface px-[3px] font-num text-[7px] font-bold leading-[10px] text-ink-faint">
          {{ protocolBadge(clientID) }}
        </span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[13px] font-bold">{{ CLIENT_META[clientID].name }}</div>
        <div class="mt-px truncate font-num text-[10px] text-ink-faint">{{ subtitle(clientID) }}</div>
        <div class="mt-1 flex items-center gap-[5px]">
          <span class="size-[5px] shrink-0" :class="TONE_DOT_CLASS[tone(clientID)]"></span>
          <span class="truncate font-num text-[10px] font-bold tracking-[0.04em]" :class="TONE_TEXT_CLASS[tone(clientID)]">
            {{ statusText(clientID) }}
          </span>
        </div>
      </div>
    </button>
  </div>
</template>
