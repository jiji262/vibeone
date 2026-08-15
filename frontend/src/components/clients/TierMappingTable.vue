<script setup>
// 每一档写成一句人话:「在 Claude Code 里选 Sonnet 时 → 某渠道的某模型」。
// 句子本身就是解释,徽标说明这一档是怎么来的,点「改」就地换,不弹窗。
import Select from "@/components/ui/Select.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { CLIENT_CODEX, CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { PROVENANCE_TONE, provenanceLabel } from "@/state/tierMapping";
import { computed, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  binding: { type: Object, required: true },
  providers: { type: Array, required: true },
  rows: { type: Array, required: true },
  saving: { type: Boolean, default: false },
});
const emit = defineEmits(["change"]);

const BADGE_CLASS = {
  ok: "border-hairline-strong text-ink-3",
  warn: "border-warn bg-warn-tint text-warn-ink",
  danger: "border-danger-edge bg-danger-surface text-danger-ink",
};

const editingTier = ref("");
const draftProviderId = ref("");
const draftModelId = ref("");

const meta = computed(() => CLIENT_META[props.clientId] || { name: "" });
const isCodex = computed(() => props.clientId === CLIENT_CODEX);

const compatibleProviders = computed(() =>
  props.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]));
const providerOptions = computed(() =>
  compatibleProviders.value.map((provider) => ({ label: provider.displayName, value: provider.id })));
const modelOptions = computed(() => {
  const provider = compatibleProviders.value.find((item) => item.id === draftProviderId.value);
  return (provider?.models ?? [])
    .filter((model) => model.enabled)
    .map((model) => ({ label: model.modelID, value: model.modelID }));
});

// 句首整句拼在 script 里,模板不穿插文本节点——否则翻译单元会被拆碎。
function leadText(row) {
  return isCodex.value ? "Codex 发出的所有请求" : `在 ${meta.value.name} 里选 ${row.label} 时`;
}

// 脚注回答用户真正会问的那个因果:以后换主渠道,这一档会不会跟着变。
function footnote(row) {
  if (row.provenance === "missing") {
    return row.overridden
      ? "这一档单独指定的模型已被停用或删除，先改成别的"
      : "还没解析出模型，先在上一步选好渠道";
  }
  if (row.provenance === "override") return "你单独指定的，换主渠道时这一档不会跟着变";
  if (row.provenance === "fallback") {
    return `${row.providerName}没有名字带 ${row.tier} 的模型，暂时用这个顶上`;
  }
  return "跟随主渠道，以后换主渠道会按模型名自动跟着换";
}

function startEdit(row) {
  if (editingTier.value === row.tier) {
    editingTier.value = "";
    return;
  }
  const current = props.binding.tierOverrides?.[row.tier];
  draftProviderId.value = current?.providerId || props.binding.primaryProviderId || "";
  draftModelId.value = current?.modelId || "";
  editingTier.value = row.tier;
}

function handleDraftProviderChange(providerId) {
  draftProviderId.value = providerId;
  draftModelId.value = "";
}

function confirmOverride(tier) {
  if (!draftProviderId.value || !draftModelId.value) return;
  emit("change", { tier, target: { providerId: draftProviderId.value, modelId: draftModelId.value } });
  editingTier.value = "";
}

function resetOverride(tier) {
  emit("change", { tier, target: null });
  editingTier.value = "";
}
</script>

<template>
  <div class="flex flex-col gap-2">
    <div v-for="row in rows" :key="row.tier" class="rounded-xl border border-hairline bg-canvas">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3">
        <span class="text-[13.5px] text-ink-2">{{ leadText(row) }}</span>
        <span class="icon-[mdi--arrow-right] text-[14px] text-ink-3"></span>
        <span v-if="row.provenance !== 'missing'" class="min-w-0 font-num text-[13.5px] font-medium text-ink" :title="row.providerHost">
          {{ row.providerName }} / {{ row.modelId }}
        </span>
        <span v-else class="text-[13.5px] text-danger-ink">未能解析</span>
        <span class="rounded border px-1.5 py-[1px] font-num text-[10.5px] font-medium" :class="BADGE_CLASS[PROVENANCE_TONE[row.provenance]]">
          {{ provenanceLabel(row.provenance, row.tier) }}
        </span>
        <button
          type="button"
          class="ml-auto shrink-0 rounded border border-hairline px-2.5 py-1 text-[12.5px] font-medium text-ink-2 transition-colors hover:border-ink hover:text-ink disabled:opacity-45"
          :disabled="saving"
          @click="startEdit(row)"
        >{{ editingTier === row.tier ? "收起" : "改这一档" }}</button>
      </div>

      <div class="px-4 pb-3 text-[12.5px] leading-[1.5] text-ink-3">{{ footnote(row) }}</div>

      <div v-if="editingTier === row.tier" class="flex flex-wrap items-end gap-3 border-t border-hairline bg-accent-tint px-4 py-3">
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[12px] text-ink-2">发往哪个渠道</span>
          <Select :model-value="draftProviderId" :options="providerOptions" placeholder="选择渠道" @update:model-value="handleDraftProviderChange" />
        </label>
        <label class="flex min-w-[180px] flex-1 flex-col gap-1">
          <span class="text-[12px] text-ink-2">用哪个模型</span>
          <Select v-model="draftModelId" :options="modelOptions" placeholder="选择模型" />
        </label>
        <div class="flex shrink-0 gap-2">
          <button
            type="button"
            class="rounded border border-hairline-strong px-3 py-2 text-[12.5px] font-semibold text-ink-2 transition-colors hover:border-ink hover:text-ink disabled:opacity-45"
            :disabled="!draftProviderId || !draftModelId || saving"
            @click="confirmOverride(row.tier)"
          >用这个</button>
          <button
            v-if="row.overridden"
            type="button"
            class="rounded border border-hairline px-3 py-2 text-[12.5px] text-ink-2 transition-colors hover:text-ink"
            @click="resetOverride(row.tier)"
          >恢复跟随主渠道</button>
        </div>
      </div>
    </div>
  </div>
</template>
