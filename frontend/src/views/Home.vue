<script setup>
import Button from "@/components/ui/Button.vue";
import HomeMetricsCard from "@/components/HomeMetricsCard.vue";
import CursorAccountCard from "@/components/CursorAccountCard.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import {
  appState,
  appViewState,
  openConfigWindow,
  openLocalLogsDirectory,
  saveRoutingMode,
  syncHomeMetrics,
  toUserError,
  toggleService,
} from "@/state/appState";
import { CLIENT_IDS } from "@/state/clientBindings";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();
const message = useMessage();

const directModeEnabled = computed(() => appState.routingMode === "upstream");
const pipelineLive = computed(() => appState.serviceRunning && !directModeEnabled.value);
const proxyAddr = computed(() => (appState.serviceRunning ? appState.proxyListenAddr : ""));

const providerCount = computed(() => appState.providers.length);
const enabledModelCount = computed(() => appState.modelAdapters.length);

// 已接管 CLI 客户端数：Cursor 走 MITM 恒在，CLI 按 ClientBinding.enabled 聚合。
const takenOverCount = computed(() => CLIENT_IDS.filter((clientID) => appState.clients?.[clientID]?.enabled).length);
const clientBoxTitle = computed(() => `${1 + takenOverCount.value} 个客户端`);
const clientBoxSub = computed(() => (takenOverCount.value > 0 ? `Cursor + ${takenOverCount.value} CLI 接管中` : "Cursor · 客户端"));

const hubDotClass = computed(() => {
  if (directModeEnabled.value) return "bg-warn";
  return appState.serviceRunning ? "bg-ok" : "bg-ink-faint";
});

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
  });
}

async function handleToggleService() {
  const result = await toggleService();
  if (!result.ok) {
    await showActionError("服务操作失败", result.error);
  }
}

function handleCopyProxyAddr() {
  if (!proxyAddr.value) {
    return;
  }
  copyTextToClipboard(proxyAddr.value);
  message.success("已复制代理地址");
}

async function handleRefreshMetrics() {
  await syncHomeMetrics().catch(() => {});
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

function handleOpenModelConfig() {
  router.push("/model-config");
}

async function handleDirectModeChange() {
  const enabled = !directModeEnabled.value;
  if (enabled) {
    const confirmed = await showModal({
      title: "切换到直连模式",
      content: "开启后 Cursor 将直接连接官方上游，本地配置的自定义模型将全部不可用。\n仅在需要临时恢复官方模型时开启。",
      confirmText: "仍要开启",
      cancelText: "取消",
    });
    if (!confirmed) {
      return;
    }
  }
  const result = await saveRoutingMode(enabled ? "upstream" : "local");
  if (!result.ok) {
    await showActionError("切换失败", result.error);
    return;
  }
  message.success(enabled ? "已切换到直连 Cursor 模式" : "已切换到本地服务模式");
}
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[920px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-[18px] flex items-center justify-between gap-4">
        <h1 class="text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">总览</h1>
        <button
          type="button"
          class="h-[34px] bg-ink px-4 text-[12.5px] font-bold text-[color:var(--v-card)] transition-opacity hover:opacity-85 active:translate-x-px active:translate-y-px disabled:opacity-50"
          :disabled="appState.serviceBusy"
          @click="handleToggleService"
        >
          {{ appState.serviceRunning ? "■ 停止服务" : "▶ 启动服务" }}
        </button>
      </div>

      <!-- 签名：请求链路 -->
      <section class="mb-3 border border-edge-strong bg-surface shadow-print">
        <div class="flex items-center justify-between border-b border-edge-soft px-[18px] py-[9px]">
          <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">SIGNAL PATH · 请求链路</span>
          <span class="font-num text-[9px] tracking-[0.1em] text-ink-faint">FIG. 01</span>
        </div>

        <div class="v-pipe flex items-center px-[26px] pb-[22px] pt-[26px]">
          <div class="shrink-0 text-center">
            <div class="mb-[7px] font-num text-[8.5px] font-bold tracking-[0.18em] text-ink-faint">A · CLIENT</div>
            <div class="min-w-[92px] border border-edge-strong bg-surface-base px-5 py-[11px]">
              <div class="whitespace-nowrap text-[13px] font-bold">{{ clientBoxTitle }}</div>
              <div class="mt-[3px] whitespace-nowrap font-num text-[9.5px] tracking-[0.1em] text-ink-faint">{{ clientBoxSub }}</div>
            </div>
          </div>

          <div class="v-wire mx-[13px] mt-[15px] h-[2px] flex-1" :class="{ 'v-wire-live': pipelineLive }"></div>

          <div class="shrink-0 text-center">
            <div class="mb-[7px] font-num text-[8.5px] font-bold tracking-[0.18em] text-brand">B · HUB</div>
            <div
              class="bg-surface px-6 py-[14px] transition-all"
              :class="pipelineLive ? 'border-[1.5px] border-brand shadow-[0_0_0_4px_var(--v-acTint)]' : 'border border-edge-strong'"
            >
              <div class="center-row justify-center gap-2 whitespace-nowrap text-[14px] font-bold">
                <span class="size-2 shrink-0" :class="hubDotClass"></span>本地代理
              </div>
              <button
                v-if="proxyAddr"
                type="button"
                class="mt-[6px] border border-dashed border-edge px-2 py-[2px] font-num text-[11px] text-ink-mute transition-colors hover:border-brand hover:text-brand"
                title="点击复制代理监听地址"
                @click="handleCopyProxyAddr"
              >
                {{ proxyAddr }} ⧉
              </button>
              <div v-else class="mt-[6px] px-2 py-[2px] font-num text-[11px] text-ink-faint">未启动</div>
            </div>
          </div>

          <div class="v-wire mx-[13px] mt-[15px] h-[2px] flex-1" :class="{ 'v-wire-live': pipelineLive }"></div>

          <div class="shrink-0 text-center">
            <div class="mb-[7px] font-num text-[8.5px] font-bold tracking-[0.18em] text-ink-faint">C · UPSTREAM</div>
            <div class="min-w-[92px] border border-edge-strong bg-surface-base px-5 py-[11px]">
              <div class="whitespace-nowrap text-[13px] font-bold">{{ providerCount }} 个 Provider</div>
              <div class="mt-[3px] whitespace-nowrap font-num text-[9.5px] tracking-[0.1em] text-ink-faint">{{ enabledModelCount }} 个模型</div>
            </div>
          </div>
        </div>

        <div v-if="appState.serviceLastError" class="mx-[18px] mb-3 border border-danger-edge bg-danger-tint px-3 py-2 text-xs text-danger-soft">
          {{ appState.serviceLastError }}
        </div>

        <div class="flex flex-wrap items-center justify-between gap-x-5 gap-y-2 border-t border-edge-soft px-[18px] py-3">
          <div>
            <div class="text-[12.5px] font-bold">
              直连模式
              <span v-if="directModeEnabled" class="ml-1.5 text-[11.5px] font-medium text-warn">已旁路 —— Cursor 正直连官方上游，本地模型不可用</span>
            </div>
            <div class="mt-px text-[11.5px] text-ink-mute">开启后 Cursor 直连官方上游，本地模型将全部失效</div>
          </div>
          <button
            type="button"
            role="switch"
            :aria-checked="directModeEnabled"
            aria-label="直连模式"
            :disabled="appState.configSaving"
            class="relative h-[24px] w-[42px] shrink-0 border-[1.5px] transition-colors disabled:opacity-55"
            :class="directModeEnabled ? 'border-warn bg-warn-tint' : 'border-edge-strong bg-surface-hover'"
            @click="handleDirectModeChange"
          >
            <span
              class="absolute top-[2px] h-[16px] w-[16px] border-[1.5px] border-edge-ink bg-surface transition-all"
              :class="directModeEnabled ? 'left-[20px] !border-warn !bg-warn' : 'left-[2px]'"
            />
          </button>
        </div>
      </section>

      <!-- 使用统计 -->
      <div class="mb-[9px] mt-[22px] flex items-baseline justify-between">
        <span class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">USAGE · 会话统计</span>
        <button
          type="button"
          class="px-2 py-1 font-num text-[9.5px] font-semibold tracking-[0.1em] text-ink-mute transition-colors hover:text-ink disabled:opacity-60"
          :disabled="appState.homeMetricsLoading"
          @click="handleRefreshMetrics"
        >
          <span :class="{ '!animate-spin inline-block': appState.homeMetricsLoading }">↻</span> 刷新
        </button>
      </div>
      <HomeMetricsCard
        :metrics="appState.homeMetrics"
        :loading="appState.homeMetricsLoading"
        :error="appState.homeMetricsError"
        @refresh="handleRefreshMetrics"
      />

      <!-- 账号 / 模型 / 本地数据 -->
      <div class="mt-[22px] grid grid-cols-1 gap-3 md:grid-cols-2">
        <CursorAccountCard />
        <div class="flex flex-col border border-edge-strong bg-surface px-[22px] py-5 shadow-print">
          <div class="flex items-center justify-between gap-3">
            <h2 class="text-[15px] font-bold text-white">模型接入</h2>
            <Button variant="primary" @click="handleOpenModelConfig">管理模型</Button>
          </div>
          <div class="mt-1.5 text-[12.5px] leading-6 text-ink-mute">
            {{ providerCount === 0 ? "还没有配置任何模型，先添加一个 Provider" : `${providerCount} 个 Provider · ${enabledModelCount} 个模型已接入 Cursor` }}
          </div>
          <div class="mt-3 border-t border-edge-soft">
            <button type="button" class="flex w-full items-center justify-between py-[10px] text-[13px] text-ink-mute transition-colors hover:text-ink" @click="handleOpenConfig">
              <span>设置目录</span>
              <span class="text-ink-faint">↗</span>
            </button>
            <button type="button" class="flex w-full items-center justify-between border-t border-edge-soft py-[10px] text-[13px] text-ink-mute transition-colors hover:text-ink" @click="handleOpenLogs">
              <span>日志目录</span>
              <span class="text-ink-faint">↗</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 链路虚线：静态为分隔线，运行中滚动流动（v-dashflow 定义在 global.css） */
.v-wire {
  background-color: transparent;
  background-image: linear-gradient(90deg, var(--v-ln) 55%, transparent 55%);
  background-size: 14px 2px;
  background-repeat: repeat-x;
}
.v-wire-live {
  background-image: linear-gradient(90deg, var(--v-ac) 55%, transparent 55%);
  animation: v-dashflow 0.9s linear infinite;
}

/* 窄宽：链路转纵向（与设计稿 v6.1 断点一致） */
@media (max-width: 900px) {
  .v-pipe {
    flex-direction: column;
    padding: 20px 18px 16px;
  }
  .v-wire {
    height: 22px !important;
    width: 2px;
    flex: none;
    margin: 8px auto;
    background-image: none;
    background-color: var(--v-ln);
    animation: none;
  }
}
</style>
