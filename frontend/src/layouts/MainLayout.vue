<script setup>
import { Window } from "@wailsio/runtime";
import {
  appState,
  syncLicenseStatus,
  syncServiceState,
  toUserError,
} from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import {
  disconnectCursorAccount,
  getCursorAccountStatus,
  startCursorAccountLogin,
} from "@/services/clientApi";
import { showModal } from "@/composables/useModal";
import { isWindows } from "@/utils/isWindows";
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();
let proxyStateTimer = null;
const proxyStatePollIntervalMs = 10000;

const cursorAccount = ref({ state: "signed_out", authId: "", email: "", error: "" });
const cursorAccountBusy = ref(false);

const relayLive = computed(() => appState.serviceRunning && appState.routingMode !== "upstream");
// Providers 是权威状态，模型数直接由它数，不依赖 ModelAdapters 这份派生投影。
const enabledModelCount = computed(() =>
  appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0));
// 已接管 CLI 客户端数：Cursor 走 MITM 恒在，CLI 按 ClientBinding.enabled 聚合。
const takenOverCount = computed(() => CLIENT_IDS.filter((clientID) => appState.clients?.[clientID]?.enabled).length);

const navItems = computed(() => [
  {
    label: "中继",
    path: "/relay",
    dot: relayLive.value ? "accent" : "idle",
    pulse: relayLive.value,
    badge: appState.serviceRunning ? "ON" : "",
    badgeTone: "accent",
  },
  {
    label: "模型",
    path: "/models",
    dot: "idle",
    badge: enabledModelCount.value ? String(enabledModelCount.value) : "",
    badgeTone: "muted",
  },
  {
    label: "客户端",
    path: "/clients",
    dot: "idle",
    badge: takenOverCount.value ? String(takenOverCount.value) : "",
    badgeTone: "muted",
  },
  { label: "用量", path: "/usage", dot: "idle", badge: "", badgeTone: "muted" },
]);

const cursorAccountSignedIn = computed(() => cursorAccount.value.state === "signed_in");
const cursorAccountWaiting = computed(() => cursorAccount.value.state === "waiting");
const accountName = computed(() => {
  if (cursorAccountSignedIn.value) {
    return cursorAccount.value.email || cursorAccount.value.authId || "Cursor 账号";
  }
  return cursorAccountWaiting.value ? "等待浏览器登录" : "未连接账号";
});
const accountHint = computed(() => {
  if (cursorAccountSignedIn.value) return "插件与 MCP 可用";
  if (cursorAccountWaiting.value) return "在浏览器完成后点这里";
  return "登录后插件市场可用";
});
// 这个登录态只喂 Cursor 控制面路由（插件市场 / MCP 注册表），
// 未登录时那些请求走 404 兜底，模型中继不受影响。
const accountTitle = computed(() => {
  if (cursorAccountSignedIn.value) {
    return `${accountName.value}\nCursorHub 自己保存的 Cursor 身份，只用于插件市场、Skills 与 MCP 的控制面请求。点击退出登录。`;
  }
  if (cursorAccountWaiting.value) {
    return "已在浏览器打开登录页；完成后点击这里刷新状态。";
  }
  return "登录后 Cursor 里的插件市场、Skills 与 MCP 才能经本机中继正常加载；不影响模型转发，也不会改变 Cursor 客户端当前账号。";
});
const accountInitial = computed(() => (accountName.value[0] || "?").toUpperCase());

// 授权异常时在「设置」入口点一个红点，详情在设置页里看。
const licenseBadge = computed(() => ({
  alert: appState.licenseExpired || appState.licenseState !== "active" || appState.licenseVerifySoon,
}));

function isNavActive(item) {
  return route.path === item.path;
}

function goNav(item) {
  if (route.path === item.path) return;
  router.push(item.path);
}

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
    showCancel: false,
  });
}

async function refreshCursorAccount() {
  cursorAccount.value = await getCursorAccountStatus();
}

async function handleAccountClick() {
  if (cursorAccountBusy.value) return;
  // 等待态点击是「我登完了，去查一下」，不该再开一次浏览器。
  if (cursorAccountWaiting.value) {
    await refreshCursorAccount().catch(() => {});
    return;
  }
  cursorAccountBusy.value = true;
  try {
    if (cursorAccountSignedIn.value) {
      const confirmed = await showModal({
        title: "退出登录",
        content: "只会退出 CursorHub 中的 Cursor 账号，不会退出 Cursor 客户端。是否继续？",
        confirmText: "退出登录",
      });
      if (!confirmed) return;
      cursorAccount.value = await disconnectCursorAccount();
      return;
    }
    cursorAccount.value = await startCursorAccountLogin();
  } catch (error) {
    await showActionError("操作失败", toUserError(error));
    await refreshCursorAccount().catch(() => {});
  } finally {
    cursorAccountBusy.value = false;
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
  void refreshCursorAccount().catch(() => {});
  proxyStateTimer = window.setInterval(() => {
    void syncServiceState().catch(() => {});
    if (cursorAccountWaiting.value) {
      void refreshCursorAccount().catch(() => {});
    }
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
});
</script>

<template>
  <div class="flex h-screen w-screen overflow-hidden bg-canvas text-ink">
    <!-- ── 侧栏：无标题栏，整体作为窗口拖拽区，顶部为 macOS 交通灯留白 ── -->
    <aside
      class="flex w-[232px] shrink-0 flex-col bg-sidebar px-[14px] pb-[18px]"
      :class="isWindows ? 'pt-[16px]' : 'pt-[16px]'"
      style="--wails-draggable: drag"
    >
      <div v-if="!isWindows" class="h-[12px] pb-[22px]"></div>

      <div class="flex items-center gap-3 px-2 pb-[26px]">
        <span class="grid size-[34px] shrink-0 place-items-center rounded-lg bg-accent text-[16px] font-semibold text-accent-on">C</span>
        <span class="min-w-0">
          <span class="block text-[16px] font-semibold tracking-[-0.01em]">CursorHub</span>
          <span class="mt-px block font-num text-[11.5px] tracking-[0.12em] text-ink-3">LOCAL RELAY</span>
        </span>
      </div>

      <nav class="flex flex-col gap-[3px]">
        <button
          v-for="item in navItems"
          :key="item.path"
          type="button"
          class="flex h-[42px] w-full items-center gap-3 rounded-md px-3 text-[15px] transition-colors"
          :class="isNavActive(item)
            ? 'bg-card font-semibold text-ink shadow-card'
            : 'font-medium text-ink-nav hover:bg-card/60'"
          style="--wails-draggable: no-drag"
          @click="goNav(item)"
        >
          <span
            class="size-[6px] shrink-0 rounded-full"
            :class="[item.dot === 'accent' ? 'bg-accent' : 'bg-dot', item.pulse ? 'atr-pulse' : '']"
          ></span>
          <span>{{ item.label }}</span>
          <span
            v-if="item.badge"
            class="ml-auto font-num font-medium"
            :class="item.badgeTone === 'accent' ? 'text-[11.5px] text-accent' : 'text-[12.5px] text-ink-3'"
          >{{ item.badge }}</span>
        </button>
      </nav>

      <div class="flex-1"></div>

      <button
        type="button"
        class="flex h-[52px] w-full items-center gap-[10px] rounded-md bg-canvas px-3 text-left transition-colors hover:bg-card"
        style="--wails-draggable: no-drag"
        :disabled="cursorAccountBusy"
        :title="accountTitle"
        @click="handleAccountClick"
      >
        <span
          class="grid size-[28px] shrink-0 place-items-center rounded-full text-[12px] font-semibold"
          :class="cursorAccountSignedIn ? 'bg-info text-info-on' : 'bg-chip text-ink-3'"
        >{{ accountInitial }}</span>
        <span class="min-w-0">
          <span class="block truncate text-[13.5px] font-semibold">{{ accountName }}</span>
          <span class="block truncate text-[12.5px] text-ink-3">{{ accountHint }}</span>
        </span>
      </button>

      <button
        type="button"
        class="mt-1.5 flex h-[42px] w-full items-center gap-3 rounded-md px-3 text-[14.5px] transition-colors"
        :class="route.path === '/settings'
          ? 'bg-card font-semibold text-ink shadow-card'
          : 'font-medium text-ink-nav hover:bg-card/60'"
        style="--wails-draggable: no-drag"
        @click="router.push('/settings')"
      >
        <span class="icon-[mdi--cog-outline] text-[16px]"></span>
        <span>设置</span>
        <span v-if="licenseBadge.alert" class="ml-auto size-[6px] rounded-full bg-danger"></span>
      </button>
    </aside>

    <!-- ── 内容区 ── -->
    <main class="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-canvas">
      <div class="absolute inset-x-0 top-0 z-999 h-[14px]" style="--wails-draggable: drag"></div>
      <div v-if="isWindows" class="absolute right-[10px] top-[8px] z-99999 center-row gap-[1px]">
        <button
          class="center-row h-[23px] w-[30px] cursor-pointer justify-center rounded-sm text-[20px] text-ink-3 transition-colors hover:bg-chip hover:text-ink"
          @click="minimizeWindow"
        >
          <span class="icon-[ic--round-minus]"></span>
        </button>
        <button
          class="center-row h-[23px] w-[30px] cursor-pointer justify-center rounded-sm text-[20px] text-ink-3 transition-colors hover:bg-chip hover:text-ink"
          @click="closeWindow"
        >
          <span class="icon-[ic--round-close]"></span>
        </button>
      </div>
      <router-view />
    </main>
  </div>
</template>
