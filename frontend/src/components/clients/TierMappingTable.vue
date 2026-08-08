<script setup>
import Select from "@/components/ui/Select.vue";
import { CLIENT_PROVIDER_TYPE, CLIENT_TIERS, resolveTierTarget, tierAlias } from "@/state/clientBindings";
import { computed, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  binding: { type: Object, required: true },
  providers: { type: Array, required: true },
});
const emit = defineEmits(["change"]);

const expandedTier = ref("");
// 覆写草稿:先选 Provider 再选模型,两项齐全才允许提交。
const draftProviderId = ref("");
const draftModelId = ref("");

const compatibleProviders = computed(() =>
  props.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);

const providerOptions = computed(() =>
  compatibleProviders.value.map((provider) => ({ label: provider.displayName, value: provider.id })),
);

const modelOptions = computed(() => {
  const provider = compatibleProviders.value.find((item) => item.id === draftProviderId.value);
  return (provider?.models ?? [])
    .filter((model) => model.enabled)
    .map((model) => ({ label: model.modelID, value: model.modelID }));
});

// rows:每档同时给出稳定别名与当前真实指向(spec §3.3 别名对照展示)。
const rows = computed(() =>
  (CLIENT_TIERS[props.clientId] || []).map((tier) => {
    const target = resolveTierTarget(props.providers, props.binding, tier);
    return {
      tier,
      alias: tierAlias(tier),
      overridden: Boolean(props.binding.tierOverrides?.[tier]),
      providerName: target?.provider?.displayName || "",
      providerHost: formatHost(target?.provider?.baseURL || ""),
      modelId: target?.model?.modelID || "",
    };
  }),
);

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

function openOverride(row) {
  if (expandedTier.value === row.tier) {
    expandedTier.value = "";
    return;
  }
  const current = props.binding.tierOverrides?.[row.tier];
  draftProviderId.value = current?.providerId || props.binding.primaryProviderId || "";
  draftModelId.value = current?.modelId || "";
  expandedTier.value = row.tier;
}

function handleDraftProviderChange(providerId) {
  draftProviderId.value = providerId;
  draftModelId.value = "";
}

function confirmOverride(tier) {
  if (!draftProviderId.value || !draftModelId.value) return;
  emit("change", { tier, target: { providerId: draftProviderId.value, modelId: draftModelId.value } });
  expandedTier.value = "";
}

function resetOverride(tier) {
  emit("change", { tier, target: null });
  expandedTier.value = "";
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <div v-for="row in rows" :key="row.tier" class="border border-edge bg-surface-base">
      <div class="flex flex-wrap items-center gap-3 px-3 py-2.5">
        <span class="w-[132px] shrink-0 font-num text-[11px] font-bold text-ink">{{ row.alias }}</span>
        <span class="shrink-0 font-num text-[10px] text-ink-faint">→</span>
        <span
          v-if="row.modelId"
          class="min-w-0 flex-1 truncate font-num text-[11px] text-ink-mute"
          :title="`${row.providerName} / ${row.modelId}`"
        >{{ row.providerHost }} / {{ row.modelId }}</span>
        <span v-else class="min-w-0 flex-1 text-[11.5px] text-danger-soft">未能解析,请检查主 Provider 的启用模型</span>
        <span v-if="row.overridden" class="shrink-0 border border-warn-edge bg-warn-tint px-1.5 py-[2px] font-num text-[9px] font-bold tracking-[0.08em] text-warn">已覆写</span>
        <span v-else class="shrink-0 px-1.5 py-[2px] text-[10.5px] text-ink-faint">跟随主 Provider</span>
        <button
          type="button"
          class="shrink-0 border border-edge px-2 py-1 text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink"
          @click="openOverride(row)"
        >{{ expandedTier === row.tier ? "收起" : "覆写" }}</button>
      </div>
      <div v-if="expandedTier === row.tier" class="flex flex-wrap items-end gap-3 border-t border-edge-soft bg-brand-tint px-3 py-3">
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[11px] text-ink-mute">覆写 Provider</span>
          <Select :model-value="draftProviderId" :options="providerOptions" placeholder="选择 Provider" @update:model-value="handleDraftProviderChange" />
        </label>
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[11px] text-ink-mute">覆写模型</span>
          <Select v-model="draftModelId" :options="modelOptions" placeholder="选择模型" />
        </label>
        <div class="flex shrink-0 gap-2">
          <button
            type="button"
            class="border border-edge-strong px-3 py-2 text-[11.5px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
            :disabled="!draftProviderId || !draftModelId"
            @click="confirmOverride(row.tier)"
          >应用覆写</button>
          <button
            v-if="row.overridden"
            type="button"
            class="border border-edge px-3 py-2 text-[11.5px] text-ink-mute transition-colors hover:text-ink"
            @click="resetOverride(row.tier)"
          >恢复跟随</button>
        </div>
      </div>
    </div>
  </div>
</template>
