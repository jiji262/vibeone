<script setup>
import stepTwoArt from "@/assets/illustrations/step2.png";
import LaunchResidueBanner from "@/components/footprint/LaunchResidueBanner.vue";
import StartChecklist from "@/components/onboarding/StartChecklist.vue";
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import AnnualBanner from "@/components/usage/annual/AnnualBanner.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, syncServiceState, toggleService } from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone } from "@/state/clientUiSelectors";
import { ONBOARDING_TOOLS, onboardingSnapshot, readChecklistPrefs, toolConnected } from "@/state/onboarding";
import { netProxyHint } from "@/state/netProxy";
import {
  UI_CLIENT_CURSOR,
  cursorCaBlocksRelay,
  cursorStatusText,
  cursorStatusTone,
  relayBadgeStatus,
  takeoverPaused,
} from "@/state/uiClients";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();
const message = useMessage();

const TONE_DOT_CLASS = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger", idle: "bg-dot" };
const TONE_TEXT_CLASS = { ok: "text-accent-ink", warn: "text-warn-ink", danger: "text-danger-ink", idle: "text-ink-2" };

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
  ...CLIENT_IDS.map((clientID) => ({
    id: clientID,
    name: CLIENT_META[clientID].name,
    path: `/clients/${clientID}`,
    ...takeoverRowStatus(appState.clients?.[clientID], appState.clientTakeoverStates?.[clientID]),
  })),
]);

function takeoverRowStatus(binding, state) {
  // 开关开着但服务停了：配置已按停止流程恢复，这时报「接管中」是假话，报「未接管」又像开关被关了。
  if (takeoverPaused(binding, appState.serviceRunning)) return { tone: "idle", text: "已暂停（服务未运行）" };
  return {
    tone: clientStatusTone(binding, state),
    // 这页只说连没连上：未接管就是「未接管」，不掺「可接管 / 未检测到安装」这类进页才需要的细节。
    text: binding?.enabled ? clientStatusText(binding, true, state) : "未接管",
  };
}

// 清单偏好只用来补 cursorConfirmed;隐私模式下访问 window.localStorage 本身就会抛错,拿不到就不带偏好。
function checklistPrefs() {
  try {
    return readChecklistPrefs(window.localStorage);
  } catch {
    return null;
  }
}
const prefs = checklistPrefs();

// 「已接入」与清单同一口径(onboarding.toolConnected),不再按行色调另数一遍。
// 统计行拼成单个模板字面量,确保 static-i18n-plugin 抽出一条完整的双占位符翻译单元,
// 而不是被模板里穿插的文本节点拆成互不相关的碎片(ru-RU 的数字变格尤其需要整句)。
const connectedText = computed(() => {
  const snapshot = onboardingSnapshot(appState, prefs);
  const connected = ONBOARDING_TOOLS.filter((toolID) => toolConnected(toolID, snapshot)).length;
  return `${connected} / ${ONBOARDING_TOOLS.length} 个工具已接入`;
});
const upstreamText = computed(() => `${providerCount.value} 个渠道`);
// 数字与量词拼成整句:拆开的话 en 会显示成「12 Model」。
const enabledModelText = computed(() => `${enabledModelCount.value} 个启用模型`);

const relayStatus = computed(() =>
  relayBadgeStatus(appState.serviceRunning, appState.routingMode, appState.cursorCAState));
// 证书没装时后端会把 Cursor 的代理设置清掉，它照旧连官方——这要自己一条横幅，
// 不能与「不经过中继」合并：两者的修法完全不同（一个去装证书，一个去开中继）。
// 旁路时不叠这条，与徽标同一优先级：那时用户自己关了中继，装不装证书都不改变现状。
const certBlocked = computed(() =>
  appState.serviceRunning && !bypassed.value && cursorCaBlocksRelay(appState.cursorCAState));

const listeners = computed(() => [
  { label: "Grok Build 端口", addr: appState.proxyListenAddr || "127.0.0.1:18080" },
  { label: "Claude Code · Codex 端口", addr: appState.relayListenAddr || "127.0.0.1:18081" },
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
    <div class="mx-auto flex w-full max-w-[1220px] flex-col gap-6 px-7 pb-10 pt-7 xl:px-10">
      <!-- ── 旗舰首屏状态主卡：一眼看清本机网关运行状态、代理环境与主开关 ── -->
      <header class="atr-surface-hero flex flex-wrap items-center justify-between gap-5 rounded-2xl border border-hairline px-7 py-6 shadow-hero">
        <div class="min-w-0">
          <div class="center-row flex-wrap gap-2.5">
            <Badge :tone="relayStatus.tone" :pulse="relayStatus.tone === 'accent'" size="sm">{{ relayStatus.text }}</Badge>
            <span class="rounded-badge border border-hairline bg-well/80 px-2.5 py-0.5 font-num text-[11.5px] font-medium text-ink-2">{{ connectedText }}</span>
            <span class="font-num text-[11px] font-medium tracking-[0.12em] text-ink-3">127.0.0.1 LOOPBACK</span>
          </div>
          <h1 class="mt-3 text-[28px] font-semibold tracking-[-0.024em] text-ink">中继控制台</h1>
          <p class="mt-1 text-[14.5px] text-ink-2">管理本机 AI 流量网关的运行状态，查看各编程工具与上游模型渠道的实时连通拓扑。</p>
        </div>

        <div class="flex flex-wrap items-center gap-3">
          <span
            v-if="appState.netProxyUsingSystem"
            class="center-row h-[40px] gap-2 rounded-md border border-hairline bg-card/90 px-3.5 text-[13px] font-medium text-ink-2 shadow-soft"
          >
            <span class="icon-[mdi--wifi] text-[15px] text-accent-ink"></span>已识别系统代理
          </span>
          <span
            v-else-if="netProxyHint(appState) === 'manual'"
            class="center-row h-[40px] gap-2 rounded-md border border-hairline bg-card/90 px-3.5 text-[13px] font-medium text-ink-2 shadow-soft"
          >
            <span class="icon-[mdi--wifi] text-[15px] text-accent-ink"></span>已使用手动代理
          </span>
          <!-- 服务停着时「启动服务」是这页唯一该做的事，用主按钮；运行时「停止服务」退为次按钮 -->
          <Button
            :variant="appState.serviceRunning ? 'secondary' : 'primary'"
            size="lg"
            :disabled="appState.serviceBusy"
            @click="handleToggleService"
          >
            <span
              class="text-[16px]"
              :class="appState.serviceRunning ? 'icon-[mdi--pause]' : 'icon-[mdi--play]'"
              aria-hidden="true"
            ></span>
            {{ appState.serviceBusy ? "处理中..." : appState.serviceRunning ? "停止服务" : "启动服务" }}
          </Button>
        </div>
      </header>

      <!-- 上手清单只做导航，选择与收起存 localStorage、不写 config，不破下面的只读铁律 -->
      <LaunchResidueBanner />
      <StartChecklist />
      <AnnualBanner waiting />

      <!-- 只读铁律：这页不放任何开关，看到问题点进客户端页改 -->
      <section class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-hairline bg-well/60 px-6 py-4">
          <div class="center-row gap-2.5">
            <span class="grid size-7 place-items-center rounded-md border border-hairline bg-card text-accent-ink shadow-soft">
              <span class="icon-[mdi--transit-connection-variant] text-[16px]" aria-hidden="true"></span>
            </span>
            <div>
              <h2 class="text-[15.5px] font-semibold text-ink">信号转发拓扑</h2>
              <p class="text-[12.5px] text-ink-3">点击任意客户端或渠道卡片即可进入对应详情页调整</p>
            </div>
          </div>
          <span class="rounded-badge border border-hairline bg-card px-3 py-1 font-num text-[11.5px] font-semibold tracking-[0.1em] text-ink-3">SIGNAL TOPOLOGY</span>
        </div>

        <!-- 窄于 xl 时整条路径转竖排：设计稿按 1440 画，内容区不足 1000 横排会把文字挤断行 -->
        <div class="flex flex-col items-stretch p-6 xl:flex-row xl:items-stretch">
          <!-- Stage 01: 编程工具 -->
          <div class="flex min-w-0 flex-[1.15] flex-col rounded-xl border border-hairline bg-well/65 p-5">
            <div class="flex items-center justify-between gap-2 pb-3.5">
              <div class="center-row gap-2">
                <span class="rounded border border-hairline bg-card px-2 py-0.5 font-num text-[11px] font-semibold text-ink-2 shadow-soft">01</span>
                <span class="text-[13.5px] font-semibold text-ink">编程工具</span>
              </div>
              <span class="font-num text-[10.5px] font-medium tracking-[0.12em] text-ink-3">CLIENTS</span>
            </div>
            <div class="flex flex-1 flex-col justify-center gap-2.5">
              <button
                v-for="row in clientRows"
                :key="row.id"
                type="button"
                class="group flex cursor-pointer items-center gap-3 rounded-lg border border-hairline bg-card px-4 py-3 text-left shadow-soft outline-none transition hover:border-accent/45 hover:bg-well-2 focus-visible:shadow-ring"
                @click="router.push(row.path)"
              >
                <span
                  class="size-2 shrink-0 rounded-full"
                  :class="[TONE_DOT_CLASS[row.tone], row.tone === 'ok' && pipelineLive ? 'atr-pulse' : '']"
                ></span>
                <!-- 工具名不截断；状态文案较长（如「已暂停（服务未运行）」）时由状态自己在标点处折行 -->
                <span class="shrink-0 text-[14px] font-semibold text-ink">{{ row.name }}</span>
                <span
                  class="min-w-0 flex-1 text-right text-[12.5px] font-medium [word-break:keep-all] [overflow-wrap:anywhere]"
                  :class="TONE_TEXT_CLASS[row.tone]"
                >{{ row.text }}</span>
                <span class="icon-[mdi--arrow-right] shrink-0 text-[15px] text-ink-3 transition-transform group-hover:translate-x-0.5 group-hover:text-accent-ink"></span>
              </button>
            </div>
          </div>

          <!-- Connector 01 -> 02 -->
          <div class="flex shrink-0 flex-col items-center justify-center gap-1.5 py-3 xl:w-[60px] xl:py-0">
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-7 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <!-- Stage 02: 本机中继 -->
          <div
            class="flex min-w-0 flex-1 flex-col rounded-xl border p-5 transition"
            :class="pipelineLive
              ? 'border-accent/45 bg-accent-sel/70 shadow-soft'
              : appState.serviceRunning
                ? 'border-warn/45 bg-warn-tint/55'
                : 'border-hairline bg-well/65'"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="center-row gap-2">
                <span
                  class="rounded border px-2 py-0.5 font-num text-[11px] font-semibold shadow-soft"
                  :class="pipelineLive ? 'border-accent/40 bg-card text-accent-ink' : 'border-hairline bg-card text-ink-2'"
                >02</span>
                <span
                  class="text-[13.5px] font-semibold"
                  :class="pipelineLive ? 'text-accent-ink' : 'text-ink'"
                >本机中继</span>
              </div>
              <span
                class="size-2.5 rounded-full"
                :class="pipelineLive ? 'bg-accent atr-pulse' : appState.serviceRunning ? 'bg-warn' : 'bg-dot'"
              ></span>
            </div>

            <div class="mt-4 flex items-baseline gap-2.5">
              <span class="text-[24px] font-semibold tracking-[-0.02em] text-ink">{{ appState.serviceRunning ? "运行中" : "未启动" }}</span>
            </div>

            <div v-if="appState.serviceRunning" class="mt-5 flex flex-col gap-2.5 border-t border-hairline pt-4">
              <div
                v-for="listener in listeners"
                :key="listener.label"
                class="flex items-center justify-between gap-2 rounded-lg border border-hairline/80 bg-card/85 px-3 py-2 text-[12.5px]"
              >
                <span class="truncate text-ink-2">{{ listener.label }}</span>
                <span class="shrink-0 font-num font-semibold text-ink">{{ listener.addr }}</span>
              </div>
            </div>

            <!-- 服务没跑时只说怎么恢复，不另加按钮：页头已经有「启动服务」 -->
            <div v-else class="mt-3.5 flex flex-col gap-3">
              <img :src="stepTwoArt" alt="一只手按下正在发出信号的按钮" class="atr-art block w-[140px]" />
              <!-- keep-all 让中文只在标点处换行，「启动服务」不被拆开；放不下时 anywhere 兜底，不溢出 -->
              <p class="text-[13.5px] leading-[1.65] text-ink-2 [text-wrap:pretty] [word-break:keep-all] [overflow-wrap:anywhere]">本机中继没有运行。点右上角「启动服务」开始转发。</p>
            </div>
          </div>

          <!-- Connector 02 -> 03 -->
          <div class="flex shrink-0 flex-col items-center justify-center gap-1.5 py-3 xl:w-[60px] xl:py-0">
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-7 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <!-- Stage 03: 你的渠道 -->
          <button
            type="button"
            class="group flex min-w-0 flex-1 cursor-pointer flex-col rounded-xl border border-hairline bg-well/65 p-5 text-left outline-none transition hover:border-accent/55 hover:bg-card hover:shadow-soft focus-visible:shadow-ring"
            @click="router.push('/models')"
          >
            <span class="flex w-full items-center justify-between gap-2">
              <span class="center-row gap-2">
                <span class="rounded border border-hairline bg-card px-2 py-0.5 font-num text-[11px] font-semibold text-ink-2 shadow-soft">03</span>
                <span class="text-[13.5px] font-semibold text-ink">你的渠道</span>
              </span>
              <span class="icon-[mdi--open-in-new] text-[15.5px] text-ink-3 transition-colors group-hover:text-accent-ink" aria-hidden="true"></span>
            </span>

            <span class="mt-4 block text-[24px] font-semibold tracking-[-0.02em] text-ink">{{ upstreamText }}</span>
            <span class="mt-1 block text-[13px] text-ink-2">管理 API Key、拉取模型与连通性测速</span>

            <span class="mt-auto flex flex-wrap items-center gap-2 pt-5">
              <span
                v-for="provider in appState.providers.slice(0, 4)"
                :key="provider.id || provider.baseURL"
                class="grid size-[30px] place-items-center rounded-md border border-hairline bg-card font-num text-[11px] font-semibold text-ink-2 shadow-soft"
                :title="provider.displayName"
              >{{ providerAbbr(provider) }}</span>
              <span class="center-row h-[30px] rounded-badge border border-accent/25 bg-accent-tint px-3 font-num text-[12px] font-semibold text-accent-ink">
                {{ enabledModelText }}
              </span>
            </span>
          </button>
        </div>

        <div v-if="appState.serviceLastError" class="mx-6 mb-5 rounded-xl border border-danger-edge bg-danger-surface px-4 py-3 text-[13.5px] text-danger-ink">
          {{ appState.serviceLastError }}
        </div>

        <!-- 证书没装 = Cursor 根本没接进来，与旁路各占一条，都只提示、不在这页改。
             中性色调：只用 Claude Code / Codex 的用户本来就不装证书，不该看到告警。 -->
        <button
          v-if="certBlocked"
          type="button"
          class="flex w-full cursor-pointer flex-wrap items-center gap-x-3 gap-y-1 border-t border-hairline bg-well/75 px-6 py-3.5 text-left text-[13.5px] text-ink-2 outline-none transition hover:bg-well focus-visible:shadow-ring"
          @click="router.push('/clients/cursor')"
        >
          <span class="icon-[mdi--shield-check-outline] text-[16px] text-ink-3" aria-hidden="true"></span>
          <span>还没安装本机根证书，你的模型暂时不会出现在 Grok Build 里。</span>
          <span class="center-row gap-1 font-semibold text-accent-ink">
            去安装<span class="icon-[mdi--arrow-right] text-[14px]" aria-hidden="true"></span>
          </span>
        </button>

        <!-- 旁路是 Cursor 独有的状态，这里只提示，开关在 Cursor 页 -->
        <button
          v-if="bypassed"
          type="button"
          class="flex w-full cursor-pointer items-center gap-2 border-t border-hairline bg-warn-tint px-6 py-3.5 text-left text-[13.5px] font-medium text-warn-ink outline-none transition hover:brightness-[0.98] focus-visible:shadow-ring"
          @click="router.push('/clients/cursor')"
        >
          <span class="icon-[mdi--alert-circle-outline] text-[16px]"></span>
          <span>你已为 Grok Build 关闭中继。</span>
          <span class="center-row gap-1 font-semibold">
            去 Grok Build 页调整<span class="icon-[mdi--arrow-right] text-[14px]" aria-hidden="true"></span>
          </span>
        </button>

        <div class="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-hairline bg-foot px-6 py-3.5">
          <button
            v-for="listener in listeners"
            :key="listener.label"
            type="button"
            class="center-row cursor-pointer gap-2 rounded-md border border-hairline bg-card px-3.5 py-1.5 text-[13px] text-ink-2 shadow-soft outline-none transition hover:border-hairline-strong hover:text-ink focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-55 disabled:shadow-none"
            :disabled="!appState.serviceRunning"
            :title="appState.serviceRunning ? '点击复制' : '服务未运行'"
            @click="handleCopyAddr(listener.addr)"
          >
            <span>{{ listener.label }}</span>
            <span class="font-num font-semibold text-ink">{{ listener.addr }}</span>
            <span v-if="appState.serviceRunning" class="icon-[mdi--content-copy] text-[13px] text-accent-ink"></span>
          </button>
          <button
            type="button"
            class="center-row ml-auto cursor-pointer gap-1.5 rounded-md px-3 py-1.5 text-[13.5px] font-semibold text-accent-ink outline-none transition hover:bg-accent-tint focus-visible:shadow-ring"
            @click="router.push('/clients/cursor')"
          >
            管理 Grok Build 接入<span class="icon-[mdi--arrow-right] text-[14px]" aria-hidden="true"></span>
          </button>
        </div>
      </section>
    </div>
  </div>
</template>
