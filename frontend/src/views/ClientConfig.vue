<script setup>
import Button from "@/components/ui/Button.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { showModal } from "@/composables/useModal";
import { applyClientTakeover, getClientTakeoverStates, getClientUIStatus, restoreClientTakeover } from "@/services/clientApi";
import {
  appState,
  reloadUserConfig,
  saveClientBinding,
  syncServiceState,
  toUserError,
} from "@/state/appState";
import { CLIENT_IDS, CLIENT_TIERS, resolveTierTarget, tierAlias } from "@/state/clientBindings";
import { Browser } from "@wailsio/runtime";
import { onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

const uiStatus = ref({});
const takeoverStatus = ref({});
const nowUnix = ref(Math.floor(Date.now() / 1000));
const togglingClientID = ref("");
let pollTimer = null;
let clockTimer = null;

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
  try {
    takeoverStatus.value = await getClientTakeoverStates();
  } catch (_error) {
    // 引擎状态失败保持上次值。
  }
}

function bindingOf(clientID) {
  return appState.clients?.[clientID] ?? null;
}

function primaryProviderOf(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.primaryProviderId) return null;
  return appState.providers.find((provider) => provider.id === binding.primaryProviderId) ?? null;
}

// tierChips:每档展示「稳定别名 → 真实指向」,覆写档带徽标(spec §3.3 别名对照)。
function tierChips(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.primaryProviderId) return [];
  return (CLIENT_TIERS[clientID] || []).map((tier) => {
    const target = resolveTierTarget(appState.providers, binding, tier);
    return {
      tier,
      alias: tierAlias(tier),
      resolved: target ? target.model.modelID : "未解析",
      overridden: Boolean(target?.overridden),
    };
  });
}

function installedOf(clientID) {
  return Boolean(uiStatus.value[clientID]?.installed);
}

function driftedOf(clientID) {
  return Boolean(bindingOf(clientID)?.enabled && takeoverStatus.value[clientID]?.drift);
}

function activityText(clientID) {
  const last = Number(uiStatus.value[clientID]?.lastRelayRequestUnix || 0);
  if (!last) return "暂无请求";
  const seconds = Math.max(0, nowUnix.value - last);
  if (seconds < 60) return `最近请求 ${seconds} 秒前`;
  if (seconds < 3600) return `最近请求 ${Math.floor(seconds / 60)} 分钟前`;
  return `最近请求 ${Math.floor(seconds / 3600)} 小时前`;
}

// 脊线三色:绿 = 接管中且中继在跑;红 = 接管中但中继未运行或外部漂移;灰 = 未接管。
function spineClass(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return "bg-edge-strong";
  if (driftedOf(clientID) || !appState.relayRunning) return "bg-danger";
  return "bg-ok";
}

function statusText(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return installedOf(clientID) ? "检测到本机安装,可接管" : "未检测到本机安装";
  if (driftedOf(clientID)) return "配置被外部修改";
  return appState.relayRunning ? "接管中" : "接管中 · 服务未运行";
}

function statusClass(clientID) {
  const binding = bindingOf(clientID);
  if (!binding?.enabled) return "text-ink-faint";
  return driftedOf(clientID) || !appState.relayRunning ? "text-danger-soft" : "text-ok";
}

function formatIndex(index) {
  return String(index + 1).padStart(2, "0");
}

function openEditor(clientID) {
  router.push({ path: "/client-editor", query: { id: clientID } });
}

function openWizard(clientID) {
  router.push({ path: "/client-editor", query: { id: clientID, wizard: "1" } });
}

async function handleToggle(clientID) {
  const binding = bindingOf(clientID);
  if (!binding || togglingClientID.value) return;
  if (!binding.enabled) {
    // 从未配置过主 Provider → 走首次接管向导,而不是裸开开关。
    if (!binding.primaryProviderId) {
      openWizard(clientID);
      return;
    }
    await persistEnabled(clientID, binding, true, "开启接管失败");
    return;
  }
  const confirmed = await showModal({
    title: "停用接管",
    content: `停用后 ${CLIENT_META[clientID].name} 将不再经过本地中继。`,
    confirmText: "停用",
    cancelText: "取消",
  });
  if (!confirmed) return;
  await persistEnabled(clientID, binding, false, "停用接管失败");
}

async function persistEnabled(clientID, binding, enabled, failTitle) {
  togglingClientID.value = clientID;
  try {
    if (!enabled) {
      // RestoreClientTakeover 引擎内「先关持久化开关,再恢复 live」(Plan 2 契约第 6 条),
      // 前端不预先保存 enabled=false;完成后重载权威配置同步开关状态。
      try {
        await restoreClientTakeover(clientID);
      } catch (error) {
        await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
      }
      await reloadUserConfig().catch(() => {});
      await refreshUIStatus();
      return;
    }
    const result = await saveClientBinding(clientID, { ...binding, enabled: true });
    if (!result.ok) {
      await showModal({ title: failTitle, content: result.error, showCancel: false });
      return;
    }
    try {
      await applyClientTakeover(clientID);
    } catch (error) {
      // Plan 2 契约第 5 条:apply 失败开关保持开、状态以 drift 呈现,不回滚;
      // 卡片随即显示「配置被外部修改」,详情页漂移横幅提供「重新应用 / 停用接管」。
      await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
    }
    await refreshUIStatus();
  } finally {
    togglingClientID.value = "";
  }
}

async function handleOpenInstallURL(clientID) {
  try {
    await Browser.OpenURL(CLIENT_META[clientID].installURL);
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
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
    <div class="mx-auto max-w-[920px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENTS</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">客户端接入</h1>
          <p class="mt-1 text-[12.5px] text-ink-mute">把 Claude Code / Codex 接到本地中继,共享统一 Provider 池,切换免重启热生效。</p>
        </div>
      </div>

      <!-- 固定两张客户端卡片(不是动态 CRUD 列表) -->
      <div class="flex flex-col gap-3">
        <div
          v-for="(clientID, listIndex) in CLIENT_IDS"
          :key="clientID"
          class="relative border border-edge-strong bg-surface pb-4 pl-[28px] pr-6 pt-[15px] shadow-print transition-colors"
        >
          <div class="absolute bottom-0 left-0 top-0 w-[3px]" :class="spineClass(clientID)"></div>

          <div class="flex flex-wrap items-center gap-[13px]">
            <span class="font-num text-[9px] font-bold tracking-[0.1em] text-ink-faint">{{ formatIndex(listIndex) }}</span>
            <div class="grid size-[34px] shrink-0 place-items-center border border-edge bg-surface-base">
              <span :class="CLIENT_META[clientID].icon" class="text-[16px]"></span>
            </div>
            <div class="min-w-0 flex-1">
              <div class="truncate text-[14px] font-bold">{{ CLIENT_META[clientID].name }}</div>
              <div class="mt-px truncate font-num text-[10.5px] text-ink-faint">
                {{ primaryProviderOf(clientID) ? primaryProviderOf(clientID).displayName : "未绑定主 Provider" }}
              </div>
            </div>
            <div class="ml-auto flex shrink-0 items-center gap-4">
              <span class="whitespace-nowrap font-num text-[10px] text-ink-faint">{{ activityText(clientID) }}</span>
              <span class="whitespace-nowrap font-num text-[10.5px] font-bold tracking-[0.06em]" :class="statusClass(clientID)">{{ statusText(clientID) }}</span>
              <!-- 接管开关(手写 switch,风格对齐 Home.vue 直连模式开关) -->
              <button
                type="button"
                role="switch"
                :aria-checked="Boolean(bindingOf(clientID)?.enabled)"
                :aria-label="`接管 ${CLIENT_META[clientID].name}`"
                :disabled="Boolean(togglingClientID) || (!installedOf(clientID) && !bindingOf(clientID)?.enabled)"
                class="relative h-[24px] w-[42px] shrink-0 border-[1.5px] transition-colors disabled:opacity-55"
                :class="bindingOf(clientID)?.enabled ? 'border-brand bg-brand-tint' : 'border-edge-strong bg-surface-hover'"
                @click="handleToggle(clientID)"
              >
                <span
                  class="absolute top-[2px] h-[16px] w-[16px] border-[1.5px] border-edge-ink bg-surface transition-all"
                  :class="bindingOf(clientID)?.enabled ? 'left-[20px] !border-brand !bg-brand' : 'left-[2px]'"
                />
              </button>
              <Button variant="default" @click="openEditor(clientID)">详情</Button>
            </div>
          </div>

          <!-- 档位 chip:别名 → 真实指向 -->
          <div v-if="tierChips(clientID).length" class="mt-2.5 flex flex-wrap gap-1.5 pl-[47px]">
            <span
              v-for="chip in tierChips(clientID)"
              :key="chip.tier"
              class="max-w-[280px] truncate border px-2 py-[3px] font-num text-[10px]"
              :class="chip.overridden ? 'border-warn-edge bg-warn-tint text-warn' : 'border-edge-soft bg-surface-base text-ink-mute'"
              :title="`${chip.alias} → ${chip.resolved}`"
            >
              {{ chip.alias }} → {{ chip.resolved }}
            </span>
          </div>

          <!-- 空态:未接管时展示安装检测结果(spec §3.2) -->
          <div v-if="!bindingOf(clientID)?.enabled" class="mt-2.5 pl-[47px]">
            <div v-if="installedOf(clientID)" class="text-[11.5px] text-ink-mute">
              已检测到本机安装,开启右上开关即可进入首次接管向导。
            </div>
            <div v-else class="flex flex-wrap items-center gap-3 text-[11.5px] text-ink-faint">
              <span>本机未检测到该客户端。</span>
              <button type="button" class="border border-edge px-2 py-[3px] text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleOpenInstallURL(clientID)">
                官方安装指引 ↗
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="mt-4 border border-edge bg-surface px-4 py-3 text-xs leading-5 text-ink-mute">
        接管前会自动快照客户端原始配置;停用接管或退出应用时恢复,客户端即回到官方直连。
      </div>
    </div>
  </div>
</template>
