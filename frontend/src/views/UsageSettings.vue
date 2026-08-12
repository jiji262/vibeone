<script setup>
import { computed, inject, onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import Button from "@/components/ui/Button.vue";
import UsageDiagnostics from "@/components/usage/UsageDiagnostics.vue";
import UsageOtelSettings from "@/components/usage/UsageOtelSettings.vue";
import UsagePricingSettings from "@/components/usage/UsagePricingSettings.vue";
import UsageSourcesSettings from "@/components/usage/UsageSourcesSettings.vue";
import UsageStorageSettings from "@/components/usage/UsageStorageSettings.vue";
import { useMessage } from "@/composables/useMessage.js";
import { createArtifactLoader } from "@/components/usage/requestArtifacts.js";
import { usageApi } from "@/services/usageApi.js";
import { createUsageSettingsStore } from "@/state/usageSettings.js";
import { defaultUsageQuery } from "@/state/usageQuery.js";
import { newestHealth } from "@/state/usageFormat.js";

const router = useRouter();
const message = useMessage();
const usageStore = inject("usageStore", null);
const settingsStore = createUsageSettingsStore();
const health = computed(() => newestHealth(settingsStore.health, usageStore?.health) || { sources: [], gaps: [] });
const currentFilter = computed(() => usageStore?.query || defaultUsageQuery());
const scanProgress = computed(() => usageStore?.scanProgress || {});
const storage = computed(() => health.value?.storage || {});
const exporting = ref(false);
const exportProgress = ref(null);
const exportArtifacts = createArtifactLoader(usageApi.artifact);
const busy = computed(() => exporting.value || settingsStore.loading || settingsStore.saving || !settingsStore.ready);

function report(result, action) {
  if (result !== null) message.success(`${action}已提交`);
  else if (settingsStore.error) message.error(settingsStore.error);
}

async function handleSourceEnabled(sourceID, enabled) {
  report(await settingsStore.setSourceEnabled(sourceID, enabled), "来源设置");
}

async function handleAddRoot(sourceID, root) {
  report(await settingsStore.addSourceRoot(sourceID, root), "自定义 root");
}

async function handleRemoveRoot(sourceID, root) {
  report(await settingsStore.removeSourceRoot(sourceID, root), "自定义 root");
}

async function handleOTel(enabled) {
  report(await settingsStore.setOTelEnabled(enabled), "OTel 设置");
}

async function handleAgent(enabled) {
  report(await settingsStore.setAgentEnabled(enabled), enabled ? "Usage agent 已启用并本地重装" : "Usage agent");
}

async function handleCheckPrice() {
  report(await settingsStore.checkPriceCatalogUpdate(), "价格表检查");
}

async function handleSetAlias(alias, model) {
  report(await settingsStore.setModelAlias(alias, model), "模型 alias");
}

async function handleScan(mode, sourceIDs = []) {
  report(await settingsStore.scan(mode, sourceIDs), mode === "rebuild_index" ? "索引重建" : "增量扫描");
}

async function handleExport(filter) {
	exporting.value = true;
	exportProgress.value = null;
	try {
		const result = await settingsStore.exportCurrent(filter);
		if (!result?.artifact?.id) return report(result, "导出");
		const complete = await exportArtifacts.download(result.artifact.id, { onProgress: (current, total) => { exportProgress.value = { current, total }; } });
		downloadExport(complete, result.artifact);
		message.success(`导出已保存（${complete.totalBytes} B）`);
	} catch (error) {
		message.error(error instanceof Error ? error.message : "导出下载失败");
	} finally {
		exporting.value = false;
	}
}

function downloadExport(complete, artifact) {
	const link = document.createElement("a");
	link.href = URL.createObjectURL(new Blob(complete.parts, { type: artifact.mediaType || "application/octet-stream" }));
	link.download = artifact.filename || "cursorhub-usage-export";
	document.body.append(link);
	link.click();
	setTimeout(() => { link.remove(); URL.revokeObjectURL(link.href); }, 0);
}

async function handleDelete(identities) {
  report(await settingsStore.deleteIdentities(identities), "定向删除");
}

onMounted(() => { void settingsStore.load(); });
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[960px] px-[30px] pb-12 pt-[26px]">
      <header class="mb-5 flex items-start justify-between gap-4">
        <div>
          <p class="font-num text-[10px] font-semibold tracking-[0.18em] text-ink-faint">LOCAL USAGE · SETTINGS</p>
          <h1 class="mt-1 text-[19px] font-bold text-ink">用量设置</h1>
          <p class="mt-1 text-xs leading-5 text-ink-mute">所有历史、索引与导出均留在本机；Relay 的采集状态固定为只读。</p>
        </div>
        <Button @click="router.push('/usage')">返回用量</Button>
      </header>

      <p v-if="settingsStore.error" class="mb-4 border border-danger-edge bg-danger-tint px-3 py-2 text-xs text-danger-soft">{{ settingsStore.error }}</p>
      <div class="grid gap-4">
        <UsageSourcesSettings
          :settings="settingsStore.settings"
          :health="health"
          :busy="busy"
          @source-enabled="handleSourceEnabled"
          @add-root="handleAddRoot"
          @remove-root="handleRemoveRoot"
        />
        <UsageOtelSettings :settings="settingsStore.settings" :health="health" :busy="busy" @change="handleOTel" />
        <UsagePricingSettings :settings="settingsStore.settings" :result="settingsStore.priceResult" :busy="busy" @check="handleCheckPrice" @set-alias="handleSetAlias" />
		<UsageStorageSettings :storage="storage" :filter="currentFilter" :scan-progress="scanProgress" :export-progress="exportProgress" :busy="busy" @export="handleExport" @rebuild="handleScan('rebuild_index')" @delete="handleDelete" />
        <UsageDiagnostics :health="health" :busy="busy" @scan="handleScan('scan')" @agent-change="handleAgent" />
      </div>
    </div>
  </div>
</template>
