<script setup>
import Badge from "@/components/ui/Badge.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import CursorAccessCard from "@/components/cursor/CursorAccessCard.vue";
import CursorAccountCard from "@/components/cursor/CursorAccountCard.vue";
import CursorCertificateCard from "@/components/cursor/CursorCertificateCard.vue";
import CursorStatCards from "@/components/cursor/CursorStatCards.vue";
import RelayModeCard from "@/components/cursor/RelayModeCard.vue";
import RecentFailures from "@/components/diagnostics/RecentFailures.vue";
import UsagePanel from "@/components/usage/UsagePanel.vue";
import { appState, syncCursorCAStatus, syncHomeMetrics, syncServiceState } from "@/state/appState";
import { cursorStatusText, cursorStatusTone } from "@/state/uiClients";
import { computed, onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const TAB_OPTIONS = [
  { label: "概览", value: "overview" },
  { label: "用量", value: "usage" },
];
const TONE_BADGE = { ok: "accent", warn: "warn", danger: "danger", idle: "neutral" };

const relayCardRef = ref(null);
// certCardRef 指向证书卡片组件(Task 11 创建)；本任务先接好 ref 与分流逻辑，
// 组件不存在时 scrollIntoView 前的 `?.` 保护会让它安全地什么都不做。
const certCardRef = ref(null);

const activeTab = computed(() => (route.path.endsWith("/usage") ? "usage" : "overview"));
const tone = computed(() => cursorStatusTone(appState.serviceRunning, appState.routingMode, appState.cursorCAState));
const statusText = computed(() => cursorStatusText(appState.serviceRunning, appState.routingMode, appState.cursorCAState));

function selectTab(value) {
  router.push(value === "usage" ? "/clients/cursor/usage" : "/clients/cursor");
}

// 窄窗下「经本机中继」卡与证书卡都可能滚出首屏，点状态徽标按具体原因分流——
// 证书没装(idle)、证书残留与不经过中继(warn)对应的卡不同,不能用 tone 当唯一判据。
const bypassed = computed(() => appState.routingMode === "upstream");
const certNeedsAction = computed(() =>
  ["untrusted", "needs_attention", "error"].includes(appState.cursorCAState));
// 证书没装是 Cursor 接入的第一道门槛：证书卡置顶并加 warn 左竖线。
// 两处挂载点互斥，任一时刻只有一个实例持有 certCardRef。
const certFirst = computed(() => appState.cursorCAState === "untrusted");

function scrollToStatusSource() {
  if (certNeedsAction.value) {
    certCardRef.value?.$el?.scrollIntoView({ behavior: "smooth", block: "center" });
    return;
  }
  if (!bypassed.value) return;
  relayCardRef.value?.$el?.scrollIntoView({ behavior: "smooth", block: "center" });
}

onMounted(async () => {
  await syncServiceState().catch(() => {});
  void syncHomeMetrics().catch(() => {});
  void syncCursorCAStatus().catch(() => {});
});
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <header class="flex flex-wrap items-center gap-x-5 gap-y-3 px-6 pb-[18px] pt-[26px] xl:px-10">
      <div class="min-w-0">
        <h1 class="text-[26px] font-semibold tracking-[-0.02em]">Cursor</h1>
        <p class="mt-[5px] text-[14px] text-ink-2">代理接入 · 服务运行时生效：先安装本机根证书，再完全退出并重开 Cursor</p>
      </div>
      <div class="ml-auto flex items-center gap-3">
        <button type="button" :disabled="!bypassed && !certNeedsAction" @click="scrollToStatusSource">
          <Badge :tone="TONE_BADGE[tone]" :pulse="tone === 'ok'" size="sm">{{ statusText }}</Badge>
        </button>
        <SegmentedControl :model-value="activeTab" :options="TAB_OPTIONS" aria-label="Cursor 页签" @update:model-value="selectTab" />
      </div>
    </header>

    <div class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-6 pb-8 xl:px-10 [&>*]:shrink-0">
      <template v-if="activeTab === 'overview'">
        <CursorCertificateCard v-if="certFirst" ref="certCardRef" emphasized />
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <CursorAccessCard />
          <CursorAccountCard />
        </div>
        <CursorCertificateCard v-if="!certFirst" ref="certCardRef" />
        <RelayModeCard ref="relayCardRef" />
        <CursorStatCards />
        <RecentFailures client-id="cursor" />
      </template>

      <UsagePanel v-else />
    </div>
  </div>
</template>
