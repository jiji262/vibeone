<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, syncServiceState, toggleService } from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone } from "@/state/clientUiSelectors";
import { UI_CLIENT_CURSOR, cursorStatusText, cursorStatusTone } from "@/state/uiClients";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();
const message = useMessage();

const TONE_DOT_CLASS = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger", idle: "bg-dot" };
const TONE_TEXT_CLASS = { ok: "text-accent-ink", warn: "text-warn-ink", danger: "text-danger-ink", idle: "text-ink-3" };

const bypassed = computed(() => appState.routingMode === "upstream");
const pipelineLive = computed(() => appState.serviceRunning && !bypassed.value);

const providerCount = computed(() => appState.providers.length);
// Providers 是权威状态，模型数直接由它数，不依赖 ModelAdapters 这份派生投影。
const enabledModelCount = computed(() =>
  appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0));

// A 格是「谁接着」的连通清单，不是用量榜：Cursor 走代理恒在，Claude / Codex 看接管开关。
const clientRows = computed(() => [
  {
    id: UI_CLIENT_CURSOR,
    name: CLIENT_META[UI_CLIENT_CURSOR].name,
    path: "/clients/cursor",
    tone: cursorStatusTone(appState.serviceRunning, appState.routingMode, appState.cursorCAState),
    text: cursorStatusText(appState.serviceRunning, appState.routingMode, appState.cursorCAState),
  },
  ...CLIENT_IDS.map((clientID) => {
    const binding = appState.clients?.[clientID];
    const state = appState.clientTakeoverStates?.[clientID];
    return {
      id: clientID,
      name: CLIENT_META[clientID].name,
      path: `/clients/${clientID}`,
      tone: clientStatusTone(binding, state),
      // 这页只说连没连上：未接管就是「未接管」，不掺「可接管 / 未检测到安装」这类进页才需要的细节。
      text: binding?.enabled ? clientStatusText(binding, true, state) : "未接管",
    };
  }),
]);

// 统计行拼成单个模板字面量,确保 static-i18n-plugin 抽出一条完整的双占位符翻译单元,
// 而不是被模板里穿插的文本节点拆成互不相关的碎片(ru-RU 的数字变格尤其需要整句)。
const connectedText = computed(() => {
  const connected = clientRows.value.filter((row) => row.tone !== "idle").length;
  return `${connected} / ${clientRows.value.length} 个客户端已接入`;
});
const upstreamText = computed(() => `${providerCount.value} 个渠道`);

const relayStatus = computed(() => {
  if (bypassed.value) return { tone: "warn", text: "Cursor 已旁路" };
  if (pipelineLive.value) return { tone: "accent", text: "转发中" };
  return { tone: "neutral", text: "已停止" };
});

const listeners = computed(() => [
  { label: "代理", addr: appState.proxyListenAddr || "127.0.0.1:18080", hint: "Cursor" },
  { label: "中继", addr: appState.relayListenAddr || "127.0.0.1:18081", hint: "Claude / Codex" },
]);

function providerAbbr(provider) {
  const letters = String(provider.displayName || "").replace(/[^A-Za-z0-9]/g, "");
  if (letters.length >= 2) return letters.slice(0, 2).toUpperCase();
  return provider.type === "anthropic" ? "AN" : "OA";
}

async function handleToggleService() {
  const result = await toggleService();
  if (!result.ok) {
    await showModal({ title: "服务操作失败", content: String(result.error || "服务错误").trim() || "服务错误", showCancel: false });
  }
}

function handleCopyAddr(addr) {
  if (!appState.serviceRunning) return;
  copyTextToClipboard(addr);
  message.success(`已复制 ${addr}`);
}

onMounted(() => {
  void syncServiceState().catch(() => {});
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <header class="flex flex-wrap items-center gap-x-5 gap-y-3 px-6 pb-[22px] pt-[26px] xl:px-10">
      <div class="min-w-0">
        <h1 class="text-[26px] font-semibold tracking-[-0.02em]">中继</h1>
        <p class="mt-[5px] text-[14px] text-ink-2">本机服务的开关与连通情况</p>
      </div>
      <div class="ml-auto flex items-center gap-3">
        <span
          v-if="appState.netProxyUsingSystem"
          class="center-row h-[34px] gap-2 rounded bg-card px-[14px] text-[13.5px] text-ink-2 shadow-card"
        >
          <span class="icon-[mdi--wifi] text-[14px]"></span>已识别系统代理
        </span>
        <Button variant="secondary" size="lg" :disabled="appState.serviceBusy" @click="handleToggleService">
          {{ appState.serviceBusy ? "处理中..." : appState.serviceRunning ? "停止服务" : "启动服务" }}
        </Button>
      </div>
    </header>

    <div class="flex flex-col gap-5 px-6 pb-8 xl:px-10">
      <!-- 只读铁律：这页不放任何开关，看到问题点进客户端页改 -->
      <section class="overflow-hidden rounded-3xl bg-card shadow-raise">
        <div class="flex items-center gap-3 px-7 pt-[18px]">
          <Badge :tone="relayStatus.tone" :pulse="relayStatus.tone === 'accent'" size="sm">{{ relayStatus.text }}</Badge>
          <span class="font-num text-[12.5px] text-ink-3">{{ connectedText }}</span>
        </div>

        <!-- 窄于 xl 时整条路径转竖排：设计稿按 1440 画，内容区不足 1000 横排会把文字挤断行 -->
        <div class="flex flex-col items-stretch px-7 pb-[26px] pt-[22px] xl:flex-row xl:items-center">
          <div class="min-w-0 flex-[1.1] rounded-xl bg-well px-[18px] py-4">
            <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">客户端</span>
            <div class="mt-2.5 flex flex-col gap-1.5">
              <button
                v-for="row in clientRows"
                :key="row.id"
                type="button"
                class="flex items-center gap-2.5 rounded bg-card px-3 py-2 text-left transition-colors hover:brightness-[0.97]"
                @click="router.push(row.path)"
              >
                <span class="size-[6px] shrink-0 rounded-full" :class="TONE_DOT_CLASS[row.tone]"></span>
                <span class="min-w-0 flex-1 truncate text-[14px] font-medium">{{ row.name }}</span>
                <span class="shrink-0 text-[12.5px]" :class="TONE_TEXT_CLASS[row.tone]">{{ row.text }}</span>
                <span class="icon-[mdi--chevron-right] shrink-0 text-[14px] text-ink-3"></span>
              </button>
            </div>
          </div>

          <div class="flex shrink-0 flex-col items-center gap-[7px] py-2 xl:w-[76px] xl:py-0">
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-7 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <div
            class="min-w-0 flex-1 rounded-xl px-6 py-4 transition-all xl:py-5"
            :class="pipelineLive
              ? 'bg-accent-sel border-[1.5px] border-accent shadow-[0_0_0_5px_rgb(var(--atr-accent)/0.09)]'
              : 'bg-well border-[1.5px] border-transparent'"
          >
            <div class="font-num text-[11.5px] font-medium tracking-[0.14em]" :class="pipelineLive ? 'text-accent-ink' : 'text-ink-3'">
              本地服务
            </div>
            <div class="mt-3 text-[20px] font-semibold">{{ appState.serviceRunning ? "运行中" : "未启动" }}</div>
          </div>

          <div class="flex shrink-0 flex-col items-center gap-[7px] py-2 xl:w-[76px] xl:py-0">
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-7 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <button
            type="button"
            class="min-w-0 flex-1 rounded-xl bg-well px-[22px] py-4 text-left transition-colors hover:brightness-[0.97] xl:py-5"
            @click="router.push('/models')"
          >
            <span class="flex flex-wrap items-baseline gap-x-3 xl:block">
              <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">上游渠道</span>
              <span class="text-[20px] font-semibold xl:mt-3 xl:block">{{ upstreamText }}</span>
            </span>
            <span class="mt-2 flex flex-wrap gap-1.5 xl:mt-2.5">
              <span
                v-for="provider in appState.providers.slice(0, 3)"
                :key="provider.id || provider.baseURL"
                class="grid size-[28px] place-items-center bg-chip font-num text-[10.5px] font-medium text-ink-2"
                :title="provider.displayName"
              >{{ providerAbbr(provider) }}</span>
              <span class="center-row h-[28px] rounded bg-card px-[9px] font-num text-[12px] text-ink-3">
                {{ enabledModelCount }} 模型
              </span>
            </span>
          </button>
        </div>

        <div v-if="appState.serviceLastError" class="mx-7 mb-4 rounded-lg border border-danger-edge bg-danger-surface px-4 py-3 text-[13.5px] text-danger-ink">
          {{ appState.serviceLastError }}
        </div>

        <!-- 旁路是 Cursor 独有的状态，这里只提示，开关在 Cursor 页 -->
        <button
          v-if="bypassed"
          type="button"
          class="flex w-full items-center gap-2 border-t border-hairline bg-warn-tint px-7 py-3 text-left text-[13.5px] font-medium text-warn-ink"
          @click="router.push('/clients/cursor')"
        >
          <span class="icon-[mdi--alert-outline] text-[15px]"></span>
          Cursor 已关闭本地中继，正直连官方上游 —— 去 Cursor 页调整 →
        </button>

        <div class="flex flex-wrap items-center gap-x-6 gap-y-2 border-t border-hairline bg-foot px-7 py-4">
          <button
            v-for="listener in listeners"
            :key="listener.label"
            type="button"
            class="center-row gap-2 text-[13.5px] text-ink-2 transition-colors hover:text-ink disabled:opacity-60"
            :disabled="!appState.serviceRunning"
            :title="appState.serviceRunning ? '点击复制' : '服务未运行'"
            @click="handleCopyAddr(listener.addr)"
          >
            <span>{{ listener.label }}</span>
            <span class="font-num text-ink-1">{{ listener.addr }}</span>
            <span class="text-ink-3">{{ listener.hint }}</span>
            <span v-if="appState.serviceRunning" class="icon-[mdi--content-copy] text-[13px] text-accent-ink"></span>
          </button>
          <button type="button" class="ml-auto text-[13.5px] text-accent-ink transition-colors hover:brightness-110" @click="router.push('/clients/cursor')">
            管理客户端 →
          </button>
        </div>
      </section>
    </div>
  </div>
</template>
