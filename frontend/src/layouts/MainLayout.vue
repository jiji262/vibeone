<script setup>
import { Events, Window } from "@wailsio/runtime";
import BrandMark from "@/components/BrandMark.vue";
import ConfigHealthBanner from "@/components/ConfigHealthBanner.vue";
import ErrorBoundary from "@/components/ui/ErrorBoundary.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import {
  appState,
  syncLicenseStatus,
  syncServiceState,
} from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import { clientStatusTone } from "@/state/clientUiSelectors";
import { UI_CLIENT_CURSOR, cursorStatusTone, takeoverPaused } from "@/state/uiClients";
import { getClientTakeoverStates } from "@/services/clientApi";
import { currentTheme, setTheme } from "@/state/theme";
import { recordLiveScanProgress } from "@/state/usageScanCache";
import { isSecondaryWindow } from "@/utils/bootRoute";
import { isWindows } from "@/utils/isWindows";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();
let proxyStateTimer = null;
const proxyStatePollIntervalMs = 10000;

// 四态色映射与 ClientRail 时期同源:ok/warn/danger/idle,新增 warn 与 danger 两个分支,
// 让配置漂移、快照损坏在任何页面都看得见,而不必先进客户端页。
const TONE_DOT_CLASS = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger", idle: "bg-dot" };

// 接管状态只在主窗口轮询:独立「模型配置」窗口加载同一个 SPA,
// 不跳过的话每 10 秒会对每个客户端多做一次文件探测。
// 结果写进 appState.clientTakeoverStates,中继页与客户端页共读,不各起一条轮询。

const relayLive = computed(() => appState.serviceRunning && appState.routingMode !== "upstream");
// Providers 是权威状态，模型数直接由它数，不依赖 ModelAdapters 这份派生投影。
const enabledModelCount = computed(() =>
  appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0));

const sidebarPortSummary = computed(() => {
  const addr = String(appState.proxyListenAddr || "127.0.0.1:18080");
  const port = addr.split(":").at(-1) || "18080";
  return `:${port}`;
});

// 「用量」项的扫描脉冲:直接听 usage:scan-progress 事件,不依赖用量页是否打开。
// 静默窗口 60s:进度事件只在候选完成后节流上报,大文件处理中可达分钟级无事件,
// 窗口太短会闪烁;仍保留自动熄灭,容错事件流中断或终态事件丢失。
const scanActive = ref(false);
let scanQuietTimer = null;
let offScanProgress = null;
function noteScanEvent(payload) {
  const data = payload?.data ?? payload ?? {};
  recordLiveScanProgress(data);
  const terminal = data.status === "complete" || data.status === "failed" || data.status === "skipped";
  const running = !terminal && Number(data.total) > 0 && Number(data.completed) < Number(data.total);
  scanActive.value = running;
  if (scanQuietTimer) window.clearTimeout(scanQuietTimer);
  scanQuietTimer = running ? window.setTimeout(() => { scanActive.value = false; }, 60_000) : null;
}

const cursorTone = computed(() => cursorStatusTone(appState.serviceRunning, appState.routingMode, appState.cursorCAState));

// 接管开着但服务停了:配置已按停止流程恢复,CLI 并不走本机中继,点灰而不是绿;与中继页「已暂停」同口径。
function takeoverTone(clientID) {
  const binding = appState.clients?.[clientID];
  if (takeoverPaused(binding, appState.serviceRunning)) return "idle";
  return clientStatusTone(binding, appState.clientTakeoverStates?.[clientID]);
}

// 侧栏分两组:上面是所有工具共用的中继、模型与用量,下面是每个编程工具各自的接入与配置。
const navGroups = computed(() => [
  {
    key: "shared",
    title: "控制台",
    items: [
      {
        label: "中继",
        path: "/relay",
        icon: "icon-[mdi--transit-connection-variant]",
        tone: relayLive.value ? "ok" : (appState.serviceRunning ? "warn" : "idle"),
        pulse: relayLive.value,
        badge: appState.serviceRunning ? "ON" : "",
        badgeTone: "accent",
      },
      {
        label: "模型",
        path: "/models",
        icon: "icon-[mdi--cube-outline]",
        tone: "idle",
        badge: enabledModelCount.value ? String(enabledModelCount.value) : "",
        badgeTone: "muted",
      },
      {
        label: "用量",
        path: "/usage",
        icon: "icon-[mdi--chart-box-outline]",
        tone: scanActive.value ? "ok" : "idle",
        pulse: scanActive.value,
        badge: "",
        badgeTone: "muted",
      },
    ],
  },
  {
    key: "tools",
    title: "编程工具",
    items: [
      {
        label: CLIENT_META[UI_CLIENT_CURSOR].name,
        path: "/clients/cursor",
        icon: CLIENT_META[UI_CLIENT_CURSOR].icon || "icon-[mdi--cursor-default-outline]",
        tone: cursorTone.value,
        pulse: cursorTone.value === "ok",
        badge: "",
        badgeTone: "muted",
      },
      ...CLIENT_IDS.map((clientID) => ({
        label: CLIENT_META[clientID].name,
        path: `/clients/${clientID}`,
        icon: CLIENT_META[clientID].icon || "icon-[mdi--console-line]",
        tone: takeoverTone(clientID),
        pulse: false,
        badge: "",
        badgeTone: "muted",
      })),
    ],
  },
]);

// 授权异常时在「设置」入口点一个红点，详情在设置页里看。
const licenseBadge = computed(() => ({
  alert: appState.licenseExpired || appState.licenseState !== "active" || appState.licenseVerifySoon,
}));

// 底部两项同一规格:激活页删掉上手步骤后,「指南」是它们的去处。
const footerItems = computed(() => [
  { label: "指南", path: "/guide", icon: "icon-[mdi--book-open-outline]", alert: false },
  { label: "设置", path: "/settings", icon: "icon-[mdi--cog-outline]", alert: licenseBadge.value.alert },
]);

function toggleTheme() {
  setTheme(currentTheme.value === "night" ? "day" : "night");
}

// 前缀匹配:Cursor 页的用量子路由(/clients/cursor/usage)也要让侧栏项保持高亮。
function isNavActive(item) {
  return route.path === item.path || route.path.startsWith(`${item.path}/`);
}

function goNav(item) {
  if (route.path === item.path) return;
  router.push(item.path);
}

async function refreshTakeoverStates() {
  if (isSecondaryWindow) return;
  try {
    appState.clientTakeoverStates = await getClientTakeoverStates();
  } catch (_error) {
    // 探测失败保持上一次状态，不影响导航可用。
  }
}

async function minimizeWindow() {
  await Window.Minimise();
}

async function closeWindow() {
  await new Promise((resolve) => setTimeout(resolve, 200));
  await Window.Hide();
}

onMounted(() => {
  offScanProgress = Events.On("usage:scan-progress", noteScanEvent);
  void refreshTakeoverStates();
  proxyStateTimer = window.setInterval(() => {
    void syncServiceState().catch(() => {});
    void refreshTakeoverStates();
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
  offScanProgress?.();
  if (scanQuietTimer) window.clearTimeout(scanQuietTimer);
  if (proxyStateTimer) {
    window.clearInterval(proxyStateTimer);
    proxyStateTimer = null;
  }
});
</script>

<template>
  <div class="flex h-screen w-screen overflow-hidden bg-canvas text-ink">
    <!-- ── 侧栏：无标题栏，整体作为窗口拖拽区，顶部为 macOS 交通灯留白 ── -->
    <aside
      class="flex w-[248px] shrink-0 flex-col border-r border-hairline bg-sidebar px-3.5 pb-4 pt-3.5"
      style="--wails-draggable: drag"
    >
      <div v-if="!isWindows" class="h-[16px] pb-4"></div>

      <div class="flex items-center gap-3 px-2 pb-4">
        <BrandMark :size="36" />
        <span class="min-w-0 flex-1">
          <span class="block text-[16px] font-semibold leading-tight tracking-[-0.02em] text-ink">VibeOne</span>
          <span class="mt-0.5 block font-num text-[10.5px] font-medium tracking-[0.14em] text-ink-3">LOCAL AI GATEWAY</span>
        </span>
      </div>

      <!-- 全局服务状态指示槽：在任意子页面都能一眼确认本机中继是否在跑 -->
      <button
        type="button"
        class="mb-5 flex cursor-pointer items-center gap-2.5 rounded-xl border px-3 py-2.5 text-left shadow-soft outline-none transition focus-visible:shadow-ring"
        :class="relayLive
          ? 'border-accent/30 bg-card text-ink hover:border-accent/55'
          : appState.serviceRunning
            ? 'border-warn/35 bg-warn-tint text-warn-ink hover:bg-card'
            : 'border-hairline bg-card/80 text-ink-2 hover:border-hairline-strong hover:bg-card'"
        style="--wails-draggable: no-drag"
        @click="router.push('/relay')"
      >
        <span
          class="grid size-6 shrink-0 place-items-center rounded-full"
          :class="relayLive ? 'bg-accent-tint' : appState.serviceRunning ? 'bg-warn-tint' : 'bg-well'"
        >
          <span
            class="size-[7px] rounded-full"
            :class="[
              relayLive ? 'bg-accent atr-pulse' : appState.serviceRunning ? 'bg-warn' : 'bg-dot',
            ]"
          ></span>
        </span>
        <span class="min-w-0 flex-1">
          <span class="block truncate text-[13px] font-semibold">
            {{ appState.serviceRunning ? "中继运行中" : "中继未启动" }}
          </span>
        </span>
        <span
          v-if="appState.serviceRunning"
          class="rounded-badge border border-hairline bg-well px-2 py-0.5 font-num text-[11px] font-medium text-ink-2"
        >{{ sidebarPortSummary }}</span>
      </button>

      <nav v-for="group in navGroups" :key="group.key" class="flex flex-col gap-1 pb-4">
        <div class="center-row gap-2 px-2.5 pb-1">
          <span v-if="group.title" class="font-num text-[11px] font-semibold tracking-[0.12em] text-ink-3">{{ group.title }}</span>
        </div>
        <button
          v-for="item in group.items"
          :key="item.path"
          type="button"
          class="group flex h-[39px] w-full cursor-pointer items-center gap-2.5 rounded-md border px-3 text-[14px] outline-none transition focus-visible:shadow-ring"
          :class="isNavActive(item)
            ? 'border-hairline bg-card font-semibold text-ink shadow-soft'
            : 'border-transparent font-medium text-ink-nav hover:bg-card/65 hover:text-ink'"
          style="--wails-draggable: no-drag"
          @click="goNav(item)"
        >
          <span
            :class="[
              item.icon,
              isNavActive(item) ? 'text-accent-ink' : 'text-ink-3 group-hover:text-ink-2',
            ]"
            class="shrink-0 text-[16.5px] transition-colors"
            aria-hidden="true"
          ></span>
          <span class="truncate">{{ item.label }}</span>
          <span class="ml-auto flex items-center gap-2">
            <span
              v-if="item.badge"
              class="rounded-badge border px-2 py-[1px] font-num text-[11px] font-semibold leading-tight"
              :class="item.badgeTone === 'accent'
                ? 'border-accent/30 bg-accent-tint text-accent-ink'
                : 'border-hairline bg-well text-ink-2'"
            >{{ item.badge }}</span>
            <span
              v-if="item.tone !== 'idle' || group.key === 'tools'"
              class="size-[7px] shrink-0 rounded-full"
              :class="[TONE_DOT_CLASS[item.tone], item.pulse ? 'atr-pulse' : '']"
            ></span>
          </span>
        </button>
      </nav>

      <div class="flex-1"></div>

      <!-- ── 底部工具区 + 双色系（日光 / 夜幕）直觉快切 ── -->
      <div class="flex flex-col gap-2.5 border-t border-hairline pt-3" style="--wails-draggable: no-drag">
        <div class="grid grid-cols-2 gap-1.5">
          <button
            v-for="item in footerItems"
            :key="item.path"
            type="button"
            class="flex h-[36px] cursor-pointer items-center justify-center gap-1.5 rounded-md border px-2.5 text-[13px] outline-none transition focus-visible:shadow-ring"
            :class="route.path === item.path
              ? 'border-hairline bg-card font-semibold text-ink shadow-soft'
              : 'border-transparent font-medium text-ink-nav hover:bg-card/65 hover:text-ink'"
            @click="router.push(item.path)"
          >
            <span :class="[item.icon, route.path === item.path ? 'text-accent-ink' : 'text-ink-3']" class="text-[15.5px]" aria-hidden="true"></span>
            <span>{{ item.label }}</span>
            <span v-if="item.alert" class="size-[6px] rounded-full bg-danger"></span>
          </button>
        </div>

        <div
          role="group"
          aria-label="界面外观主题"
          class="grid grid-cols-2 gap-1 rounded-lg border border-hairline bg-well p-1"
        >
          <button
            type="button"
            class="center-row h-[30px] cursor-pointer justify-center gap-1.5 rounded text-[12.5px] outline-none transition focus-visible:shadow-ring"
            :class="currentTheme === 'day'
              ? 'bg-card font-semibold text-ink shadow-soft'
              : 'font-medium text-ink-2 hover:text-ink'"
            :aria-pressed="currentTheme === 'day'"
            @click="setTheme('day')"
          >
            <span class="icon-[mdi--weather-sunny] text-[14.5px]" :class="currentTheme === 'day' ? 'text-warn-ink' : 'text-ink-3'" aria-hidden="true"></span>
            <span>日光</span>
          </button>
          <button
            type="button"
            class="center-row h-[30px] cursor-pointer justify-center gap-1.5 rounded text-[12.5px] outline-none transition focus-visible:shadow-ring"
            :class="currentTheme === 'night'
              ? 'bg-card font-semibold text-ink shadow-soft'
              : 'font-medium text-ink-2 hover:text-ink'"
            :aria-pressed="currentTheme === 'night'"
            @click="setTheme('night')"
          >
            <span class="icon-[mdi--weather-night] text-[14.5px]" :class="currentTheme === 'night' ? 'text-info-ink' : 'text-ink-3'" aria-hidden="true"></span>
            <span>夜幕</span>
          </button>
        </div>
      </div>
    </aside>

    <!-- ── 内容区 ── -->
    <main class="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-canvas">
      <div class="absolute inset-x-0 top-0 z-999 h-[14px]" style="--wails-draggable: drag"></div>
      <div v-if="isWindows" class="absolute right-[10px] top-[8px] z-99999 center-row gap-1">
        <button
          class="center-row h-[24px] w-[30px] cursor-pointer justify-center rounded text-[19px] text-ink-3 transition-colors hover:bg-chip hover:text-ink"
          @click="minimizeWindow"
        >
          <span class="icon-[ic--round-minus]"></span>
        </button>
        <button
          class="center-row h-[24px] w-[30px] cursor-pointer justify-center rounded text-[19px] text-ink-3 transition-colors hover:bg-chip hover:text-ink"
          @click="closeWindow"
        >
          <span class="icon-[ic--round-close]"></span>
        </button>
      </div>
      <ConfigHealthBanner />
      <ErrorBoundary>
        <router-view />
      </ErrorBoundary>
    </main>
  </div>
</template>
