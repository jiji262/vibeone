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
  <div class="flex h-full min-h-0 flex-col">
    <header class="flex flex-wrap items-center justify-between gap-4 border-b border-hairline bg-card/45 px-8 pb-6 pt-7 xl:px-11">
      <div>
        <div class="font-num text-[11px] font-semibold tracking-[0.16em] text-accent-ink">CONFIG TAKEOVER · CLIENT</div>
        <div class="mt-1.5 flex items-center gap-3">
          <span class="grid size-9 place-items-center rounded-xl border border-hairline bg-card shadow-soft">
            <span :class="meta.icon" class="text-[20px] text-accent-ink"></span>
          </span>
          <h1 class="text-[28px] font-semibold tracking-[-0.025em] text-ink">{{ meta.name }}</h1>
          <Badge v-if="meta.beta" tone="warn" :dot="false" size="sm">Beta</Badge>
        </div>
        <p class="mt-1.5 text-[14px] text-ink-2">
          配置接管 · 改写本机配置文件，命令行、桌面端与编辑器扩展同时生效
        </p>
      </div>
      <div class="rounded-badge border border-hairline bg-card px-3.5 py-1.5 font-num text-[12px] text-ink-2 shadow-soft">
        {{ activityText }}
      </div>
    </header>

    <div class="min-h-0 flex-1 overflow-y-auto px-8 pb-10 pt-6 xl:px-11">
      <div class="mx-auto flex max-w-[1160px] flex-col gap-5">
        <!-- Beta 的理由就是这几条失效项，不写一句泛泛的「实验性」 -->
        <section v-if="meta.takeoverCaveats" class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
          <div class="flex items-center gap-2 border-b border-hairline bg-well/40 px-6 py-3.5">
            <span class="icon-[mdi--information-slab-box-outline] text-[16px] text-warn-ink"></span>
            <h2 class="text-[13.5px] font-semibold text-ink">接管期间会失效的内容</h2>
          </div>
          <!-- 两列台账：文件名一列对齐，说明一列对齐，长说明在自己那一列里折行 -->
          <dl class="divide-y divide-hairline text-[13px] leading-[1.65]">
            <div
              v-for="item in meta.takeoverCaveats"
              :key="item.file"
              class="grid grid-cols-1 gap-1 px-6 py-3 sm:grid-cols-[180px_1fr] sm:items-baseline sm:gap-4"
            >
              <dt class="font-num text-[12px] font-medium text-ink">{{ item.file }}</dt>
              <dd class="min-w-0 text-ink-2">{{ item.body }}</dd>
            </div>
          </dl>
        </section>

        <div v-if="relayDownNotice" class="rounded-xl border border-warn border-l-[3px] bg-warn-tint px-5 py-3.5 text-[13px] font-semibold text-warn-ink">
          {{ relayDownNotice }}
        </div>

        <ClientDetailPanel
          :key="clientId"
          :client-id="clientId"
          :installed="installed"
          :auto-open-wizard="autoOpenWizard"
          @wizard-opened="handleWizardOpened"
        />

        <RecentFailures :key="`failures-${clientId}`" :client-id="clientId" />

        <div class="flex items-start gap-3 rounded-2xl border border-hairline bg-well/60 px-6 py-4 text-[13px] leading-[1.7] text-ink-2">
          <span class="icon-[mdi--restore] mt-[3px] shrink-0 text-[16px] text-accent-ink"></span>
          <span>
            停止服务、停用接管或退出时，配置会恢复成本次接管前的设置：Claude Code 的 settings.json 与 Codex 的 config.toml 只还原接管写入的几项，Codex 的 auth.json 整份恢复。
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
