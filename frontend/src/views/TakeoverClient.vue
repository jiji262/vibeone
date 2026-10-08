<script setup>
import Badge from "@/components/ui/Badge.vue";
import ClientDetailPanel from "@/components/clients/ClientDetailPanel.vue";
import RecentFailures from "@/components/diagnostics/RecentFailures.vue";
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
// 停服时 StopProxy 按开关恢复快照、不翻开关,启动时 applyEnabledClients 重新接管
// (internal/client/lifecycle_stop.go、lifecycle_start.go)。没开接管时「配置已临时恢复」不成立,不提示。
const relayDownNotice = computed(() => (!appState.relayRunning && appState.clients?.[clientId.value]?.enabled
  ? `本机中继没有运行，${meta.value.name} 现在不经过你的渠道；配置已经临时恢复，启动服务后会按开关重新接管。`
  : ""));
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
          <div class="flex items-center gap-2.5">
            <h1 class="text-[26px] font-semibold tracking-[-0.02em]">{{ meta.name }}</h1>
            <Badge v-if="meta.beta" :dot="false" size="sm">Beta</Badge>
          </div>
          <p class="mt-[5px] text-[14px] text-ink-2">
            配置接管 · 改写本机配置文件，命令行、桌面端与编辑器扩展同时生效
          </p>
        </div>
        <div class="font-num text-[13px] text-ink-3">{{ activityText }}</div>
      </div>

      <!-- Beta 的理由就是这几条失效项，不写一句泛泛的「实验性」 -->
      <section v-if="meta.takeoverCaveats" class="mb-4 rounded-2xl bg-card px-6 py-4 shadow-card">
        <h2 class="text-[14px] font-semibold">接管期间会失效的内容</h2>
        <!-- 两列网格：文件名一列对齐，说明一列对齐，长说明在自己那一列里折行 -->
        <dl class="mt-2 grid grid-cols-[auto_1fr] items-baseline gap-x-4 gap-y-1.5 text-[13.5px] leading-[1.65]">
          <template v-for="item in meta.takeoverCaveats" :key="item.file">
            <dt class="font-num text-[12.5px] text-ink">{{ item.file }}</dt>
            <dd class="min-w-0 text-ink-2">{{ item.body }}</dd>
          </template>
        </dl>
      </section>

      <div v-if="relayDownNotice" class="mb-4 rounded-lg border border-warn bg-warn-tint px-4 py-3 text-[13.5px] font-semibold text-warn-ink">
        {{ relayDownNotice }}
      </div>

      <ClientDetailPanel
        :key="clientId"
        :client-id="clientId"
        :installed="installed"
        :auto-open-wizard="autoOpenWizard"
        @wizard-opened="handleWizardOpened"
      />

      <RecentFailures :key="`failures-${clientId}`" class="mt-4" :client-id="clientId" />

      <div class="mt-4 rounded-2xl bg-well px-6 py-4 text-[13.5px] leading-[1.7] text-ink-2">
        停止服务、停用接管或退出时，配置会恢复成本次接管前的设置：Claude Code 的 settings.json 与 Codex 的 config.toml 只还原接管写入的几项，Codex 的 auth.json 整份恢复。
      </div>
    </div>
  </div>
</template>
