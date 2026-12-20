<script setup>
import UsagePricingPanel from "@/components/settings/UsagePricingPanel.vue";
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { useUsageConversion } from "@/composables/useUsageConversion";
import { otelWriteNotes } from "@/state/onboarding";
import {
  USAGE_CONVERTING_TEXT,
  legacyDatabaseRemovable,
  legacyDatabaseText,
  legacyRemovalModal,
  legacyRemovedText,
} from "@/state/usageLegacyDatabase";
import { createUsageSettingsStore } from "@/state/usageSettings";
import {
  PRICE_CATALOG_NOTE,
  USAGE_SOURCE_ROWS,
  otelEnableConfirmText,
  otelFailureText,
  priceCatalogText,
  priceCheckResultText,
  sourceEnabled,
  sourceHealthText,
} from "@/state/usageSettingsView";
import { isWindows } from "@/utils/isWindows";
import { computed, onMounted, ref } from "vue";

// 设置页「用量」分区:历史扫描与实时统计开关、价格表。后端能力早已就绪(internal/bridge/usage.go),
// 这里只接界面。后台采集器开关不接:它已退役,开启会把 launchd agent 装回来。
const message = useMessage();
const store = createUsageSettingsStore();
const otelError = ref("");
const converting = useUsageConversion({ health: () => store.health, poll: store.load, onFinished: store.load });

const otelEnabled = computed(() => store.settings?.otelEnabled === true);
const errorText = computed(() => (converting.value ? "" : otelError.value || store.error));
const legacyText = computed(() => legacyDatabaseText(store.health, isWindows.value));
const priceText = computed(() => priceCatalogText(store.settings?.pricing));
const priceResultText = computed(() => priceCheckResultText(store.priceResult));
// 后端没给开关时按开启显示,与写回时的缺省一致(usageSettings.settingsUpdatePayload)。
const communityAutoUpdate = computed(() => store.settings?.communityPriceAutoUpdate !== false);
const healthTexts = computed(() =>
  Object.fromEntries(USAGE_SOURCE_ROWS.map((row) => [row.id, sourceHealthText(store.health, row.healthID)])),
);

onMounted(() => {
  void store.load();
});

async function handleSourceChange(row, next) {
  otelError.value = "";
  await store.setSourceEnabled(row.id, next);
}

// 开启会改写两份 CLI 配置:先展示与改动清单同源的写入说明,用户确认后才写。
function confirmOTelEnable() {
  return showModal({ title: "开启实时用量统计", content: otelEnableConfirmText(otelWriteNotes()), confirmText: "开启" });
}

async function handleOTelChange(next) {
  otelError.value = "";
  if (next && !(await confirmOTelEnable())) return;
  const result = await store.setOTelEnabled(next);
  if (result === null) {
    otelError.value = otelFailureText(next, store.error);
    return;
  }
  message.success(next ? "实时用量统计已开启" : "实时用量统计已关闭");
}

async function handleCheckPrice() {
  otelError.value = "";
  await store.checkPriceCatalogUpdate();
}

async function handleCommunityAutoUpdate(next) {
  otelError.value = "";
  await store.setCommunityAutoUpdate(next);
}

async function handleUpdateCommunity() {
  otelError.value = "";
  await store.updateCommunityPrices();
}

async function handleRemoveLegacy() {
  otelError.value = "";
  if (!(await showModal(legacyRemovalModal(store.health, isWindows.value)))) return;
  const result = await store.removeLegacyDatabase();
  if (result === null) return;
  if (result.changed) message.error("没有删除：旧库在转换之后又被写过");
  else message.success(legacyRemovedText(result));
}
</script>

<template>
  <section class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
      <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">06</span>
      <h2 class="text-[15px] font-semibold text-ink">用量</h2>
    </div>
    <p v-if="converting" class="border-b border-hairline bg-well/35 px-6 py-3 text-[12.5px] leading-[1.6] text-ink-1">
      <span class="font-semibold">正在转换用量库</span> · {{ USAGE_CONVERTING_TEXT }}
    </p>
    <div v-for="(row, idx) in USAGE_SOURCE_ROWS" :key="row.id" class="flex min-h-[58px] items-center gap-4 px-6 py-3" :class="idx > 0 ? 'border-t border-hairline' : ''">
      <span class="min-w-0">
        <span class="block text-[14px] font-medium text-ink">{{ row.label }}</span>
        <span class="block text-[12.5px] leading-[1.6] text-ink-2">{{ row.description }}</span>
        <span v-if="healthTexts[row.id]" class="block font-num text-[12px] text-ink-3">{{ healthTexts[row.id] }}</span>
      </span>
      <Switch
        bare
        class="ml-auto"
        :label="row.label"
        :enabled="sourceEnabled(store.settings, row)"
        :disabled="!store.ready"
        :busy="store.saving"
        @change="(next) => handleSourceChange(row, next)"
      />
    </div>
    <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
      <span class="min-w-0">
        <span class="block text-[14px] text-ink">实时用量统计</span>
        <span class="block text-[12.5px] leading-[1.6] text-ink-2">
          让 Claude Code 与 Codex 把用量直接发到本机 127.0.0.1:18082，为此要在它们的配置里写入导出设置；关闭时撤下这段设置、恢复你原来的值，正在运行的 Claude Code / Codex 重启后生效。
        </span>
      </span>
      <Switch
        bare
        class="ml-auto"
        label="实时用量统计"
        :enabled="otelEnabled"
        :disabled="!store.ready"
        :busy="store.saving"
        @change="handleOTelChange"
      />
    </div>
    <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
      <span class="min-w-0">
        <span class="block text-[14px] text-ink">价格表</span>
        <span class="block font-num text-[12.5px] text-ink-2">{{ priceText }}</span>
      </span>
      <Button class="ml-auto" variant="secondary" size="sm" :disabled="store.saving || converting" @click="handleCheckPrice">检查价格表</Button>
    </div>
    <p class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-2">{{ PRICE_CATALOG_NOTE }}</p>
    <p v-if="priceResultText" class="border-t border-hairline bg-well/35 px-6 py-3 text-[12.5px] leading-[1.6] text-ink-1">
      {{ priceResultText }}
    </p>
    <UsagePricingPanel
      :pricing="store.settings?.pricing"
      :auto-update="communityAutoUpdate"
      :ready="store.ready"
      :busy="store.saving"
      :result="store.communityResult"
      :notice="store.communityNotice"
      @toggle-auto-update="handleCommunityAutoUpdate"
      @update-now="handleUpdateCommunity"
    />
    <div v-if="legacyText" class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
      <span class="min-w-0">
        <span class="block text-[14px] text-ink">旧版用量库</span>
        <span class="block text-[12.5px] leading-[1.6] text-ink-2">{{ legacyText }}</span>
      </span>
      <Button v-if="legacyDatabaseRemovable(store.health)" class="ml-auto" variant="secondary" size="sm" :disabled="store.saving" @click="handleRemoveLegacy">删除旧库</Button>
    </div>
    <p v-if="errorText" class="border-t border-hairline bg-danger-surface px-6 py-3 text-[12.5px] leading-[1.6] text-danger-ink">
      {{ errorText }}
    </p>
  </section>
</template>
