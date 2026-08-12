<script setup>
import { Window } from "@wailsio/runtime";
import LocaleSelect from "@/components/LocaleSelect.vue";
import { useMessage } from "@/composables/useMessage";
import {
  appState,
  deactivateLicense,
  appViewState,
  checkForAppUpdates,
  openConfigWindow,
  syncLicenseStatus,
  syncServiceState,
  toUserError,
  updateViewState,
} from "@/state/appState";
import { currentTheme, toggleTheme } from "@/state/theme";
import { createUsageStore } from "@/state/usageState";
import { createUsageRouteState, isUsageRoute, refreshUsageRouteConnection, startUsageRouteState } from "@/router/usageRoute";
import { showModal } from "@/composables/useModal";
import { isWindows } from "@/utils/isWindows";
import { computed, onMounted, onUnmounted, provide } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();
const message = useMessage();
let proxyStateTimer = null;
const proxyStatePollIntervalMs = 10000;
const usageHealthPollIntervalMs = 5000;
const usageStore = createUsageStore();
let stopUsageRouteState = null;
const usageRouteState = createUsageRouteState(usageStore);

provide("usageStore", usageStore);

const navItems = [
  { n: "01", label: "总览", path: "/", match: ["/"] },
  { n: "02", label: "模型接入", path: "/model-config", match: ["/model-config", "/model-editor"] },
  { n: "03", label: "客户端接入", path: "/client-config", match: ["/client-config"] },
  { n: "04", label: "用量", path: "/usage", match: ["/usage"] },
];

const proxyBadgeText = computed(() => {
  if (appState.netProxyUsingSystem) {
    return "已识别系统代理";
  }
  return "";
});

// 标题栏右侧的服务状态：与总览页状态点同一数据源。
const statusDotClass = computed(() => {
  const tone = appViewState.serviceStatusTone;
  if (tone === "running") return "bg-ok";
  if (tone === "partial") return "bg-warn";
  return "bg-ink-faint";
});

function isNavActive(item) {
  if (item.path === "/usage") return isUsageRoute(route);
  return item.match.includes(route.path);
}

function goNav(item) {
  if (route.path === item.path) return;
  router.push(item.path);
}

// 授权状态徽章：有效 / 待校验 / 失效。
const licenseBadge = computed(() => {
  if (appState.licenseExpired) return { text: "已到期", cls: "text-danger" };
  if (appState.licenseState !== "active") return { text: "未激活", cls: "text-danger" };
  if (appState.licenseVerifySoon) return { text: "待校验", cls: "text-warn" };
  return { text: "已激活", cls: "text-ok" };
});

async function handleDeactivate() {
  const confirmed = await showModal({
    title: "解绑本机",
    content: "解绑后本机将停止中继服务并回到激活页，激活码名额会归还。是否继续？",
    confirmText: "解绑",
    cancelText: "取消",
    showCancel: true,
  });
  if (!confirmed) return;
  const result = await deactivateLicense();
  if (!result.ok) {
    await showModal({ title: "解绑失败", content: result.error, showCancel: false });
    return;
  }
  router.replace("/activate");
}

async function handleOpenSettingsDir() {
  try {
    await openConfigWindow();
  } catch (error) {
    await showModal({
      title: "打开失败",
      content: toUserError(error),
      showCancel: false,
    });
  }
}

async function minimizeWindow() {
  await Window.Minimise();
}

async function closeWindow() {
  await new Promise((resolve) => setTimeout(resolve, 200));
  await Window.Hide();
}

async function handleCheckForUpdates() {
  if (updateViewState.footerBusy || updateViewState.footerDownloading) {
    return;
  }
  const loadingMessageID = message.loading("检查更新中...");
  try {
    await checkForAppUpdates();
  } finally {
    if (loadingMessageID) {
      message.remove(loadingMessageID);
    }
  }
}

onMounted(() => {
  stopUsageRouteState = startUsageRouteState(usageStore, usageHealthPollIntervalMs);
  proxyStateTimer = window.setInterval(() => {
    void syncServiceState().catch(() => {});
    // 后台心跳可能在运行期把授权作废（撤销 / 封禁 / 到期）。
    // 不主动同步的话，界面会停在「已激活」而服务其实已被停掉。
    void syncLicenseStatus()
      .then(() => {
        if (appState.licenseState !== "active") {
          router.replace("/activate");
        }
      })
      .catch(() => {});
  }, proxyStatePollIntervalMs);
});

onUnmounted(() => {
  if (proxyStateTimer) {
    window.clearInterval(proxyStateTimer);
    proxyStateTimer = null;
  }
  stopUsageRouteState?.();
});
</script>

<template>
  <div class="flex h-screen w-screen flex-col overflow-hidden bg-surface-base text-ink">
    <div class="flex min-h-0 flex-1">
      <!-- ── 侧栏：无标题栏，整体作为窗口拖拽区，顶部为 macOS 交通灯留白 ── -->
      <aside
        class="flex w-[184px] shrink-0 flex-col gap-[2px] border-r border-edge-strong bg-surface-side px-[10px] pb-[12px]"
        :class="isWindows ? 'pt-[14px]' : 'pt-[40px]'"
        style="--wails-draggable: drag"
      >
        <div class="flex items-center gap-[10px] px-[8px] pb-[14px] pt-[2px]">
          <div class="grid size-[30px] shrink-0 place-items-center bg-brand text-[14px] font-extrabold text-brand-on">C</div>
          <div class="min-w-0">
            <div class="whitespace-nowrap text-[13px] font-bold leading-[1.2] text-ink">CursorHub</div>
            <div class="mt-[2px] whitespace-nowrap font-num text-[8.5px] tracking-[0.18em] text-ink-faint">LOCAL RELAY</div>
          </div>
        </div>

        <button
          v-for="item in navItems"
          :key="item.path"
          type="button"
          class="flex h-[36px] w-full items-center gap-[10px] border-l-[3px] px-[10px] text-[13px] font-semibold transition-colors"
          :class="isNavActive(item)
            ? 'border-brand bg-brand-tint text-ink'
            : 'border-transparent text-ink-mute hover:text-ink'"
          style="--wails-draggable: no-drag"
          @click="goNav(item)"
        >
          <span class="shrink-0 font-num text-[9px] tracking-[0.08em]" :class="isNavActive(item) ? 'text-brand' : 'text-ink-faint'">{{ item.n }}</span>
          <span>{{ item.label }}</span>
        </button>

        <div class="flex-1"></div>

        <button
          type="button"
          class="flex h-[34px] w-full items-center justify-between px-[10px] text-[12.5px] font-semibold text-ink-mute transition-colors hover:bg-surface-hover hover:text-ink"
          style="--wails-draggable: no-drag"
          :title="appState.licenseMaskedKey ? `激活码 ${appState.licenseMaskedKey} · 点击解绑本机` : '解绑本机'"
          @click="handleDeactivate"
        >
          <span>授权</span>
          <span class="font-num text-[9px] font-bold tracking-[0.12em]" :class="licenseBadge.cls">{{ licenseBadge.text }}</span>
        </button>
        <button
          type="button"
          class="flex h-[34px] w-full items-center justify-between px-[10px] text-[12.5px] font-semibold text-ink-mute transition-colors hover:bg-surface-hover hover:text-ink"
          style="--wails-draggable: no-drag"
          @click="toggleTheme"
        >
          <span>主题</span>
          <span class="border border-edge-strong px-[8px] py-[3px] font-num text-[9px] font-bold tracking-[0.14em]">◐ {{ currentTheme === "paper" ? "PAPER" : "INK" }}</span>
        </button>
        <div class="mx-[4px] my-[8px] border-t border-edge-soft"></div>
        <button
          type="button"
          class="flex h-[34px] w-full items-center gap-[10px] px-[10px] text-[12.5px] font-semibold text-ink-mute transition-colors hover:bg-surface-hover hover:text-ink"
          style="--wails-draggable: no-drag"
          @click="handleOpenSettingsDir"
        >
          <span class="icon-[mdi--folder-cog-outline] text-[14px]"></span>
          <span>设置目录</span>
        </button>
      </aside>

      <!-- ── 内容区 ── -->
      <main class="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-surface-base">
        <div class="absolute inset-x-0 top-0 z-9999 h-[14px]" style="--wails-draggable: drag"></div>
        <div
          v-if="isWindows"
          class="absolute right-[10px] top-[8px] z-99999 center-row gap-[1px]"
        >
          <button
            class="text-[20px] center-row justify-center w-[30px] h-[23px] text-ink-faint hover:bg-surface-hover hover:text-ink cursor-pointer"
            @click="minimizeWindow"
          >
            <span class="icon-[ic--round-minus]"></span>
          </button>
          <button
            class="text-[20px] center-row justify-center w-[30px] h-[23px] text-ink-faint hover:bg-surface-hover hover:text-ink cursor-pointer"
            @click="closeWindow"
          >
            <span class="icon-[ic--round-close]"></span>
          </button>
        </div>
        <router-view />
      </main>
    </div>

    <!-- ── 状态条 ── -->
    <footer
      class="flex h-[28px] shrink-0 items-center gap-[14px] border-t border-edge-strong bg-surface-side px-[16px] font-num text-[9px] tracking-[0.1em] text-ink-faint"
    >
      <span class="center-row shrink-0 gap-[6px] whitespace-nowrap">
        <span class="size-[5px]" :class="statusDotClass"></span>
        <span>{{ updateViewState.footerVersionLabel }}</span>
      </span>
      <button
        v-if="!updateViewState.footerDownloading"
        type="button"
        class="shrink-0 cursor-pointer whitespace-nowrap text-ink-mute transition-colors hover:text-brand"
        :disabled="updateViewState.footerBusy"
        @click="handleCheckForUpdates"
      >
        检查更新 ↗
      </button>
      <div
        v-if="updateViewState.footerDownloading"
        class="flex min-w-0 flex-1 items-center gap-[10px]"
      >
        <div class="center-row min-w-0 gap-[8px]">
          <div class="h-[5px] w-[120px] overflow-hidden border border-edge bg-surface-base">
            <div class="h-full bg-brand" :style="updateViewState.footerProgressStyle"></div>
          </div>
          <span class="shrink-0 text-ink">{{ updateViewState.footerProgressText }}</span>
        </div>
      </div>
      <div v-if="proxyBadgeText" class="center-row shrink-0 gap-[4px] leading-none" aria-live="polite">
        <span class="icon-[mdi--wifi] text-[12px]"></span>
        <span class="truncate">{{ proxyBadgeText }}</span>
      </div>
      <span class="shrink-0 whitespace-nowrap">{{ usageRouteState.agentText }}</span>
      <span class="shrink-0 whitespace-nowrap">{{ usageRouteState.eventText }}</span>
      <span class="shrink-0 whitespace-nowrap">{{ usageRouteState.freshnessText }}</span>
      <span class="shrink-0 whitespace-nowrap">{{ usageRouteState.gapText }}</span>
      <button
        v-if="usageRouteState.canReconnect"
        type="button"
        class="shrink-0 cursor-pointer whitespace-nowrap text-ink-mute transition-colors hover:text-brand"
        @click="refreshUsageRouteConnection(usageStore)"
      >
        检查重连
      </button>
      <span class="flex-1"></span>
      <span v-if="appState.serviceRunning && appState.relayRunning" class="shrink-0 whitespace-nowrap">中继 {{ appState.relayListenAddr }}</span>
      <span v-if="appState.serviceRunning" class="shrink-0 whitespace-nowrap">代理 {{ appState.proxyListenAddr }}</span>
      <span class="shrink-0 whitespace-nowrap tracking-[0.22em]">LOCAL RELAY</span>
      <LocaleSelect
        :border="false"
        aria-label="界面语言"
        wrapper-class="w-auto"
        button-class="h-[22px] bg-transparent px-1 text-[11px] !text-ink-mute !hover:text-ink"
        menu-class="text-[12px]"
      />
    </footer>
  </div>
</template>
