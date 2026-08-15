<script setup>
import ClientDetailPanel from "@/components/clients/ClientDetailPanel.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { getClientUIStatus } from "@/services/clientApi";
import { appState, reloadUserConfig, syncServiceState } from "@/state/appState";
import { formatActivityText } from "@/state/clientUiSelectors";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const uiStatus = ref({});
const nowUnix = ref(Math.floor(Date.now() / 1000));
let pollTimer = null;
let clockTimer = null;

const clientId = computed(() => String(route.params.clientId || ""));
const meta = computed(() => CLIENT_META[clientId.value] || { name: "" });
const installed = computed(() => Boolean(uiStatus.value[clientId.value]?.installed));
const autoOpenWizard = computed(() => String(route.query.wizard || "") === "1");
const activityText = computed(
  () => formatActivityText(uiStatus.value[clientId.value]?.lastRelayRequestUnix, nowUnix.value),
);

async function refreshUIStatus() {
  try {
    const rows = await getClientUIStatus();
    const next = {};
    for (const row of Array.isArray(rows) ? rows : []) {
      if (row?.clientId) next[row.clientId] = row;
    }
    uiStatus.value = next;
  } catch (_error) {
    // 探测失败不阻塞页面,保持上一次状态。
  }
}

// 向导已按 query.wizard=1 自动打开,清掉该 query 避免刷新时重复触发。
function handleWizardOpened() {
  router.replace({ path: `/clients/${clientId.value}` });
}

onMounted(async () => {
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  await refreshUIStatus();
  pollTimer = window.setInterval(refreshUIStatus, 10000);
  clockTimer = window.setInterval(() => {
    nowUnix.value = Math.floor(Date.now() / 1000);
  }, 1000);
});

onUnmounted(() => {
  if (pollTimer) window.clearInterval(pollTimer);
  if (clockTimer) window.clearInterval(clockTimer);
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="px-6 pb-8 pt-[26px] xl:px-10">
      <div class="mb-5 flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 class="text-[26px] font-semibold tracking-[-0.02em]">{{ meta.name }}</h1>
          <p class="mt-[5px] text-[14px] text-ink-2">
            配置接管 · 改写本机配置文件，命令行、桌面端与编辑器扩展同时生效
          </p>
        </div>
        <div class="font-num text-[13px] text-ink-3">{{ activityText }}</div>
      </div>

      <div v-if="!appState.relayRunning" class="mb-4 rounded-lg bg-danger-surface px-4 py-3 text-[13.5px] font-semibold text-danger-ink">
        中继服务未运行，已接管的客户端暂时无法通过本机网关生效。
      </div>

      <ClientDetailPanel
        :key="clientId"
        :client-id="clientId"
        :installed="installed"
        :auto-open-wizard="autoOpenWizard"
        @wizard-opened="handleWizardOpened"
      />

      <div class="mt-4 rounded-2xl bg-well px-6 py-4 text-[13.5px] leading-[1.7] text-ink-2">
        接管前会自动备份原来的配置；停用接管或退出应用时自动还原，客户端回到官方直连。
      </div>
    </div>
  </div>
</template>
