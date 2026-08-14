<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import Tooltip from "@/components/ui/Tooltip.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import {
  appState,
  checkForAppUpdates,
  openConfigWindow,
  openLocalLogsDirectory,
  saveIncludeCacheWriteInHitRate,
  saveRoutingMode,
  syncHomeMetrics,
  toUserError,
  toggleService,
  updateViewState,
} from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import {
  cacheHitRates,
  deriveTokens,
  estimateCost,
  formatFull,
  formatPercent,
  formatUSD,
  rate,
  splitCompact,
} from "@/state/usageMetrics";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted } from "vue";

const message = useMessage();

const directMode = computed(() => appState.routingMode === "upstream");
const pipelineLive = computed(() => appState.serviceRunning && !directMode.value);
const proxyAddr = computed(() => (appState.serviceRunning ? appState.proxyListenAddr : ""));

const providerCount = computed(() => appState.providers.length);
// Providers 是权威状态，模型数直接由它数，不依赖 ModelAdapters 这份派生投影。
const enabledModelCount = computed(() =>
  appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0));
const takenOverCount = computed(() => CLIENT_IDS.filter((clientID) => appState.clients?.[clientID]?.enabled).length);

const clientTitle = computed(() => (takenOverCount.value > 0 ? `Cursor + ${takenOverCount.value} 个 CLI` : "Cursor"));

const relayStatus = computed(() => {
  if (directMode.value) return { tone: "warn", text: "已旁路" };
  if (pipelineLive.value) return { tone: "accent", text: "转发中" };
  return { tone: "neutral", text: "已停止" };
});

const tokens = computed(() => deriveTokens(appState.homeMetrics));
const hitRates = computed(() => cacheHitRates(tokens.value));
const includeCacheWrite = computed(() => appState.includeCacheWriteInHitRate);
const cacheHitRate = computed(() => (includeCacheWrite.value ? hitRates.value.withWrite : hitRates.value.default));
const cost = computed(() => estimateCost(tokens.value));
const validTurnsRate = computed(() => rate(appState.homeMetrics.validTurnsTotal, appState.homeMetrics.turnsTotal));
const requestTokens = computed(() => splitCompact(tokens.value.request));

// 今日转发量：usage.json 的按日桶里取当天那格，没有就显示累计。
const todayCalls = computed(() => {
  const days = appState.homeMetrics.daily || [];
  const last = days[days.length - 1];
  return last ? last.providerCalls : 0;
});

const cacheTooltip = computed(() => [
  `当前口径：${includeCacheWrite.value ? "计入缓存创建" : "默认口径"}`,
  `公式：缓存读取 /（缓存读取 +${includeCacheWrite.value ? " 缓存创建 +" : ""} 非缓存输入）`,
  `默认 ${formatPercent(hitRates.value.default, 2)}% · 计入创建 ${formatPercent(hitRates.value.withWrite, 2)}%`,
].join("\n"));

function providerAbbr(provider) {
  const letters = String(provider.displayName || "").replace(/[^A-Za-z0-9]/g, "");
  if (letters.length >= 2) return letters.slice(0, 2).toUpperCase();
  return provider.type === "anthropic" ? "AN" : "OA";
}

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
    showCancel: false,
  });
}

async function handleToggleService() {
  const result = await toggleService();
  if (!result.ok) {
    await showActionError("服务操作失败", result.error);
  }
}

function handleCopyProxyAddr() {
  if (!proxyAddr.value) return;
  copyTextToClipboard(proxyAddr.value);
  message.success(`已复制 ${proxyAddr.value}`);
}

async function handleDirectModeChange(enabled) {
  if (enabled) {
    const confirmed = await showModal({
      title: "切换到直连模式",
      content: "开启后 Cursor 将直接连接官方上游，本地配置的自定义模型将全部不可用。\n仅在需要临时恢复官方模型时开启。",
      confirmText: "仍要开启",
    });
    if (!confirmed) return;
  }
  const result = await saveRoutingMode(enabled ? "upstream" : "local");
  if (!result.ok) {
    await showActionError("切换失败", result.error);
    return;
  }
  message.success(enabled ? "已切换到直连 Cursor 模式" : "已切换到本地服务模式");
}

async function handleToggleCacheScope() {
  const result = await saveIncludeCacheWriteInHitRate(!includeCacheWrite.value);
  if (!result?.ok) {
    await showActionError("保存失败", result?.error);
  }
}

async function handleOpenConfig() {
  try {
    await openConfigWindow();
  } catch (error) {
    await showActionError("打开失败", toUserError(error));
  }
}

async function handleOpenLogs() {
  try {
    await openLocalLogsDirectory();
  } catch (error) {
    await showActionError("打开失败", toUserError(error));
  }
}

async function handleCheckForUpdates() {
  if (updateViewState.footerBusy || updateViewState.footerDownloading) return;
  const loadingID = message.loading("检查更新中...");
  try {
    await checkForAppUpdates();
  } finally {
    if (loadingID) message.remove(loadingID);
  }
}

onMounted(() => {
  void syncHomeMetrics().catch(() => {});
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <header class="flex flex-wrap items-center gap-x-5 gap-y-3 px-6 pb-[22px] pt-[26px] xl:px-10">
      <div class="min-w-0">
        <h1 class="text-[26px] font-semibold tracking-[-0.02em]">中继</h1>
        <div class="mt-[5px] text-[14px] text-ink-2">Cursor 的模型请求正经本机转发到你的 Provider</div>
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
      <!-- 信号路径 A → B → C -->
      <section class="overflow-hidden rounded-3xl bg-card shadow-raise">
        <div class="flex items-center gap-3 px-7 pt-[18px]">
          <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">SIGNAL PATH</span>
          <Badge :tone="relayStatus.tone" :pulse="relayStatus.tone === 'accent'" size="sm">{{ relayStatus.text }}</Badge>
          <span class="ml-auto font-num text-[13px] text-ink-3">
            {{ appState.serviceRunning ? "本地服务模式" : "未启动" }}
          </span>
        </div>

        <!-- 窄于 xl 时整条路径转竖排：设计稿按 1440 画，内容区不足 1000 横排会把文字挤断行 -->
        <div class="flex flex-col items-stretch px-7 pb-[30px] pt-[26px] xl:flex-row xl:items-center">
          <div class="min-w-0 flex-1 rounded-xl bg-well px-[22px] py-4 xl:py-5">
            <div class="flex flex-wrap items-baseline gap-x-3 xl:block">
              <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">A · 客户端</span>
              <span class="truncate text-[20px] font-semibold xl:mt-3 xl:block">{{ clientTitle }}</span>
            </div>
            <div class="mt-1 text-[13.5px] text-ink-2 xl:mt-1.5">安装目录未改动 · 仅改用户配置</div>
          </div>

          <div class="flex shrink-0 flex-col items-center gap-[7px] py-2 xl:w-[76px] xl:py-0">
            <span class="font-num text-[11.5px] text-ink-3">{{ todayCalls }} 次/日</span>
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-5 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <div
            class="min-w-0 flex-[1.35] rounded-xl px-6 py-4 transition-all xl:py-5"
            :class="pipelineLive
              ? 'bg-accent-sel border-[1.5px] border-accent shadow-[0_0_0_5px_rgb(var(--atr-accent)/0.09)]'
              : 'bg-well border-[1.5px] border-transparent'"
          >
            <div class="font-num text-[11.5px] font-medium tracking-[0.14em]" :class="pipelineLive ? 'text-accent-ink' : 'text-ink-3'">
              B · 本地代理
            </div>
            <div class="mt-2 flex flex-wrap items-baseline gap-x-3 gap-y-2 xl:mt-3">
              <span class="whitespace-nowrap text-[20px] font-semibold">{{ appState.serviceRunning ? "运行中" : "未启动" }}</span>
              <button
                v-if="proxyAddr"
                type="button"
                class="center-row h-[30px] gap-2 rounded bg-card px-3 font-num text-[14px] text-ink-1 transition-colors hover:text-ink"
                title="点击复制代理监听地址"
                @click="handleCopyProxyAddr"
              >
                {{ proxyAddr }}<span class="icon-[mdi--content-copy] text-[13px] text-accent"></span>
              </button>
            </div>
            <div class="mt-3 flex flex-wrap gap-x-6 gap-y-3">
              <span class="flex flex-col gap-[2px]">
                <span class="whitespace-nowrap font-num text-[18px] font-medium">
                  {{ formatPercent(validTurnsRate) }}<span class="text-[12px] text-ink-3">%</span>
                </span>
                <span class="whitespace-nowrap text-[12.5px] text-ink-2">有效轮次</span>
              </span>
              <span class="flex flex-col gap-[2px]">
                <span class="whitespace-nowrap font-num text-[18px] font-medium">{{ formatFull(appState.homeMetrics.providerCallsTotal) }}</span>
                <span class="whitespace-nowrap text-[12.5px] text-ink-2">累计转发</span>
              </span>
              <span class="flex flex-col gap-[2px]">
                <span class="whitespace-nowrap font-num text-[18px] font-medium">
                  {{ takenOverCount + 1 }}<span class="text-[12px] text-ink-3"> 个</span>
                </span>
                <span class="whitespace-nowrap text-[12.5px] text-ink-2">已接管客户端</span>
              </span>
            </div>
          </div>

          <div class="flex shrink-0 flex-col items-center gap-[7px] py-2 xl:w-[76px] xl:py-0">
            <span class="font-num text-[11.5px] text-ink-3">{{ providerCount }} 路</span>
            <span class="atr-wire hidden w-full xl:block" :class="{ 'atr-wire-live': pipelineLive }"></span>
            <span class="atr-wire-v h-5 xl:hidden" :class="{ 'atr-wire-live': pipelineLive }"></span>
          </div>

          <div class="min-w-0 flex-1 rounded-xl bg-well px-[22px] py-4 xl:py-5">
            <div class="flex flex-wrap items-baseline gap-x-3 xl:block">
              <span class="font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-3">C · 上游</span>
              <span class="text-[20px] font-semibold xl:mt-3 xl:block">{{ providerCount }} 个 Provider</span>
            </div>
            <div class="mt-2 flex flex-wrap gap-1.5 xl:mt-2.5">
              <span
                v-for="provider in appState.providers.slice(0, 3)"
                :key="provider.id || provider.baseURL"
                class="grid size-[28px] place-items-center rounded bg-card font-num text-[10.5px] font-medium text-ink-2"
                :title="provider.displayName"
              >{{ providerAbbr(provider) }}</span>
              <span class="center-row h-[28px] rounded bg-card px-[9px] font-num text-[12px] text-ink-3">
                {{ enabledModelCount }} 模型
              </span>
            </div>
          </div>
        </div>

        <div v-if="appState.serviceLastError" class="mx-7 mb-4 rounded-lg border border-danger-edge bg-danger-surface px-4 py-3 text-[13.5px] text-danger-ink">
          {{ appState.serviceLastError }}
        </div>

        <div class="flex items-center gap-4 border-t border-hairline bg-foot px-7 py-4">
          <div class="min-w-0">
            <div class="text-[14.5px] font-semibold">
              直连模式
              <span v-if="directMode" class="ml-2 text-[13.5px] font-medium text-warn-ink">已旁路 —— Cursor 正直连官方上游，本地模型不可用</span>
            </div>
            <div class="mt-0.5 text-[13.5px] text-ink-2">开启后 Cursor 直连官方上游，本地模型全部失效</div>
          </div>
          <Switch
            bare
            class="ml-auto"
            label="直连模式"
            :enabled="directMode"
            :disabled="appState.configSaving"
            @change="handleDirectModeChange"
          />
        </div>
      </section>

      <!-- 统计卡：全部取自本机 usage.json 累计口径 -->
      <div class="grid grid-cols-2 gap-4 lg:grid-cols-[1.2fr_1fr_1fr_1fr]">
        <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
          <div class="center-row gap-1.5 text-[14px] text-ink-2">
            缓存命中率<Tooltip :content="cacheTooltip" />
          </div>
          <div class="mt-2.5 font-num text-[42px] font-medium leading-none tracking-[-0.03em] text-accent-ink">
            {{ formatPercent(cacheHitRate) }}<span class="text-[22px]">%</span>
          </div>
          <div class="mt-3 h-[5px] overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full bg-accent transition-[width] duration-300" :style="{ width: `${(cacheHitRate || 0) * 100}%` }"></span>
          </div>
          <button type="button" class="mt-2 text-[13px] text-ink-3 transition-colors hover:text-accent-ink" @click="handleToggleCacheScope">
            {{ includeCacheWrite ? "计入缓存创建" : "默认口径" }} · 累计 · 点击切换
          </button>
        </div>

        <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
          <div class="text-[14px] text-ink-2">对话轮次</div>
          <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">
            {{ formatFull(appState.homeMetrics.turnsTotal) }}
          </div>
          <div class="mt-2.5 text-[13.5px] text-ink-2">
            有效 {{ formatFull(appState.homeMetrics.validTurnsTotal) }} · 异常 {{ formatFull(appState.homeMetrics.invalidTurnsTotal) }}
          </div>
        </div>

        <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
          <div class="text-[14px] text-ink-2">Token 消耗</div>
          <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">
            {{ requestTokens.value }}<span class="text-[17px] text-ink-3">{{ requestTokens.unit }}</span>
          </div>
          <div class="mt-2.5 text-[13.5px] text-ink-2">Prompt {{ splitCompact(tokens.prompt).value }}{{ splitCompact(tokens.prompt).unit }}</div>
        </div>

        <div class="rounded-2xl bg-card px-6 py-[22px] shadow-card">
          <div class="text-[14px] text-ink-2">按 Opus 价格估算</div>
          <div class="mt-2.5 font-num text-[30px] font-medium leading-none tracking-[-0.02em]">{{ formatUSD(cost.total) }}</div>
          <div class="mt-2.5 text-[13.5px] text-ink-2">缓存省下 {{ formatUSD(cost.saved) }}</div>
        </div>
      </div>

      <!-- 本机文件 -->
      <div class="flex items-center gap-3.5 rounded-2xl bg-well px-6 py-4">
        <span class="text-[14px] text-ink-2">本机文件</span>
        <button
          type="button"
          class="center-row h-[32px] gap-2 rounded bg-card px-[13px] text-[13.5px] font-medium transition-colors hover:text-accent-ink"
          @click="handleOpenConfig"
        >
          设置目录 <span class="icon-[mdi--open-in-new] text-[13px] text-ink-3"></span>
        </button>
        <button
          type="button"
          class="center-row h-[32px] gap-2 rounded bg-card px-[13px] text-[13.5px] font-medium transition-colors hover:text-accent-ink"
          @click="handleOpenLogs"
        >
          日志目录 <span class="icon-[mdi--open-in-new] text-[13px] text-ink-3"></span>
        </button>

        <div v-if="updateViewState.footerDownloading" class="ml-auto flex items-center gap-3">
          <span class="font-num text-[13px] text-ink-3">正在下载 {{ updateViewState.footerProgressText }}</span>
          <span class="h-[6px] w-[120px] overflow-hidden rounded-full bg-track-2">
            <span class="block h-full rounded-full bg-accent transition-[width] duration-300" :style="updateViewState.footerProgressStyle"></span>
          </span>
        </div>
        <button
          v-else
          type="button"
          class="ml-auto font-num text-[13px] text-ink-3 transition-colors hover:text-accent-ink disabled:opacity-60"
          :disabled="updateViewState.footerBusy"
          @click="handleCheckForUpdates"
        >
          {{ updateViewState.footerVersionLabel }} · 检查更新 ↗
        </button>
      </div>
    </div>
  </div>
</template>
