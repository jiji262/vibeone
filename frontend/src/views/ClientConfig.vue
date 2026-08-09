<script setup>
import ClientDetailPanel from "@/components/clients/ClientDetailPanel.vue";
import ClientRail from "@/components/clients/ClientRail.vue";
import { getClientTakeoverStates, getClientUIStatus } from "@/services/clientApi";
import { appState, reloadUserConfig, syncServiceState } from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import { computeHeaderStats } from "@/state/clientUiSelectors";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

// 内容区宽度(窗口宽度 − 184 侧栏)< 720px 时导航列降级为横向分段控件(spec 方向二 §1.4)。
const COMPACT_NAV_QUERY = "(max-width: 904px)";

const route = useRoute();
const router = useRouter();

const uiStatus = ref({});
const takeoverStatus = ref({});
const nowUnix = ref(Math.floor(Date.now() / 1000));
const compactNav = ref(false);
let pollTimer = null;
let clockTimer = null;
let compactMediaQuery = null;

// selectedClientId:由 query.id 驱动,非法/缺省回退第一个客户端,保证可分享/可回退。
const selectedClientId = computed(() => {
  const id = String(route.query.id || "");
  return CLIENT_IDS.includes(id) ? id : CLIENT_IDS[0];
});
const autoOpenWizard = computed(() => String(route.query.wizard || "") === "1");
const installedOfSelected = computed(() => Boolean(uiStatus.value[selectedClientId.value]?.installed));
const headerStats = computed(() => computeHeaderStats(CLIENT_IDS, appState.clients));
// headerStatsText:页头统计行拼成单个 JS 模板字面量(与 currentEffectiveText/
// formatActivityText 同一模式),确保 static-i18n-plugin 抽取出单一连贯的三占位符
// hash key,而不是被模板里穿插的独立文本节点拆成 3 个互不相关、无法正确本地化
// (尤其是 ru-RU 数字变格)的翻译单元。
const headerStatsText = computed(
  () => `${headerStats.value.totalCount} 个客户端 · ${headerStats.value.managedCount} 个已接管 · ${headerStats.value.pendingCount} 个待处理`,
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
  try {
    takeoverStatus.value = await getClientTakeoverStates();
  } catch (_error) {
    // 引擎状态失败保持上次值。
  }
}

function selectClient(clientID) {
  if (clientID === selectedClientId.value) return;
  router.push({ path: "/client-config", query: { id: clientID } });
}

// handleWizardOpened:向导已按 query.wizard=1 自动打开,清掉该 query 避免刷新时重复触发。
function handleWizardOpened() {
  router.replace({ path: "/client-config", query: { id: selectedClientId.value } });
}

function handleCompactChange(event) {
  compactNav.value = event.matches;
}

onMounted(async () => {
  compactMediaQuery = window.matchMedia(COMPACT_NAV_QUERY);
  compactNav.value = compactMediaQuery.matches;
  compactMediaQuery.addEventListener("change", handleCompactChange);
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
  compactMediaQuery?.removeEventListener("change", handleCompactChange);
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[1180px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENTS</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">客户端接入</h1>
          <p class="mt-1 text-[12.5px] text-ink-mute">把 Claude Code / Codex 接到本地中继,共享统一 Provider 池,切换免重启热生效。</p>
        </div>
        <div class="font-num text-[11px] font-bold tracking-[0.04em] text-ink-mute">
          {{ headerStatsText }}
        </div>
      </div>

      <!-- 全局态:服务未运行(spec Phase0 §3,不再逐卡标红) -->
      <div v-if="!appState.relayRunning" class="mb-4 border border-danger-edge bg-danger-tint px-3.5 py-2.5 text-[12px] font-semibold text-danger-soft">
        中继服务未运行,已接管客户端暂时无法通过本地网关生效。
      </div>

      <div class="flex gap-4" :class="compactNav ? 'flex-col' : 'flex-row items-start'">
        <ClientRail
          :compact="compactNav"
          :ui-status="uiStatus"
          :takeover-status="takeoverStatus"
          :now-unix="nowUnix"
          :selected-client-id="selectedClientId"
          @select="selectClient"
        />
        <ClientDetailPanel
          :key="selectedClientId"
          :client-id="selectedClientId"
          :installed="installedOfSelected"
          :auto-open-wizard="autoOpenWizard"
          class="min-w-0 flex-1"
          @wizard-opened="handleWizardOpened"
        />
      </div>

      <div class="mt-4 border border-edge bg-surface px-4 py-3 text-xs leading-5 text-ink-mute">
        接管前会自动快照客户端原始配置;停用接管或退出应用时恢复,客户端即回到官方直连。
      </div>
    </div>
  </div>
</template>
