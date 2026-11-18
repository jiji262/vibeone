<script setup>
import Button from "@/components/ui/Button.vue";
import AdoptExistingBar from "@/components/clients/AdoptExistingBar.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { confirmTakeoverDisable, disableDoneText, runTakeoverDisable } from "@/composables/useTakeoverDisable";
import {
  applyClientTakeover,
  detectClientDrift,
  restoreClientTakeover,
} from "@/services/clientApi";
import { appState, reloadUserConfig, toUserError } from "@/state/appState";
import { driftFieldsText } from "@/state/clientUiSelectors";
import dayjs from "dayjs";
import { computed, onMounted, onUnmounted, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  // suspended:接管写盘的窗口期。config 已说接管、live 文件还没改,
  // 这个瞬间探测到的漂移是自己造成的假警报,不该弹给用户。
  suspended: { type: Boolean, default: false },
});

const message = useMessage();
// status 是 Plan 2 的 ClientTakeoverState(字段 managed/drift/snapshotCaptured/
// snapshotCapturedAt/snapshotBroken/codexLoginMaterial),详情页单客户端轮询用 DetectClientDrift。
const status = ref(null);
const busy = ref(false);
let pollTimer = null;

const binding = computed(() => appState.clients?.[props.clientId] ?? null);
const drifted = computed(() => Boolean(binding.value?.enabled && status.value?.drift));
const driftText = computed(() => driftFieldsText(status.value));
// 快照 manifest 损坏时 Apply/Restore 都会被引擎保护性拒绝,自动修复不可用,只能给手工出路。
const snapshotBroken = computed(() => Boolean(status.value?.snapshotBroken));
// snapshotCapturedAt 是 Unix 毫秒(引擎 UnixMilli),必须格式化后展示,禁止插值裸数字。
const snapshotAtText = computed(() => {
  const millis = Number(status.value?.snapshotCapturedAt || 0);
  if (!status.value?.snapshotCaptured || millis <= 0) return "";
  return dayjs(millis).format("YYYY-MM-DD HH:mm");
});

async function refreshStatus() {
  if (props.suspended) return;
  try {
    status.value = await detectClientDrift(props.clientId);
  } catch (_error) {
    // 引擎状态拉取失败保持上次值,不打断编辑。
  }
}

// successText 可以是函数:按 action 的返回值生成提示(停用接管要带上恢复摘要)。
async function run(action, successText, failTitle) {
  if (busy.value) return;
  busy.value = true;
  try {
    const result = await action();
    await refreshStatus();
    const text = typeof successText === "function" ? successText(result) : successText;
    if (text) message.success(text);
  } catch (error) {
    await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
  } finally {
    busy.value = false;
  }
}

// 漂移处理之「重新应用」:按当前绑定重写客户端配置,覆盖外部改动。
function handleReapply() {
  void run(() => applyClientTakeover(props.clientId), "已重新应用接管配置", "重新应用失败");
}

// 「恢复官方配置」与漂移处理之「停用接管」同语义:RestoreClientTakeover 引擎内
// 「先关持久化开关,再恢复 live」(Plan 2 契约),前端不再预先保存 enabled=false;
// 完成后 reloadUserConfig 把引擎写回的 enabled=false 同步进 appState.clients。
// 接管期间有外部修改会被保留时,确认框变成三选一(保留 / 恢复接管前的值 / 取消)。
async function handleDisable() {
  const policy = await confirmTakeoverDisable(props.clientId, {
    // 与 ClientDetailPanel 的停用确认同一句:恢复的是本次接管前的设置,不一定是「官方直连」。
    title: "停用接管",
    content: `将撤下 ${CLIENT_META[props.clientId]?.name || ""} 的接管配置，恢复成本次接管前的设置，你配置的渠道不再对它生效。`,
    confirmText: "停用并恢复",
    cancelText: "取消",
  });
  if (policy === null) return;
  // 快照时间在停用前取(之后条目即丢弃);是否真的恢复了看返回的 lastRestore:停服后快照已丢弃、
  // 或条目陈旧只归档时,停用只落盘开关,文件没动。
  const restoredText = snapshotAtText.value
    ? `已恢复至本次接管前配置(快照于 ${snapshotAtText.value})`
    : "已停用接管";
  void run(async () => {
    const state = await runTakeoverDisable(props.clientId, policy);
    await reloadUserConfig().catch(() => {});
    return state;
  }, (state) => disableDoneText(restoredText, state), "停用接管失败");
}

// 漂移处理之「收录为渠道」:只把外部改动收进渠道池,不改客户端配置,要不要改用它由用户决定。
function handleAdopted() {
  message.success("已收录为渠道，可在「选择渠道」里改用它");
}

// 「检测并修复」(spec §4.5-3):Plan 2 无 RepairClientTakeover,按其注释分工组合——
// 检测半边 DetectClientDrift;修复半边:快照损坏 → 不自动修复,弹手工出路;
// 启用中且漂移 → Apply 重放;未启用但 live 仍被占位 key 接管(残留)→ Restore 恢复快照;
// 其余 → 无需修复。
async function handleRepair() {
  await run(async () => {
    const state = await detectClientDrift(props.clientId);
    status.value = state;
    if (state?.snapshotBroken) { await showModal({ title: "快照记录已损坏", content: "无法自动修复:请从备份目录 ~/.vibeone/data/usage/clients/backups/ 手工取回配置,删除损坏的 manifest.json 后重新接管。", showCancel: false }); return; }
    if (binding.value?.enabled && state?.drift) {
      await applyClientTakeover(props.clientId);
      message.success("检测到漂移,已重新应用接管配置");
      return;
    }
    if (!binding.value?.enabled && state?.managed) {
      await restoreClientTakeover(props.clientId);
      await reloadUserConfig().catch(() => {});
      message.success("检测到接管残留,已撤下接管配置");
      return;
    }
    message.success("未检测到需要修复的问题");
  }, "", "修复失败");
}

onMounted(async () => {
  await refreshStatus();
  pollTimer = window.setInterval(refreshStatus, 10000);
});

onUnmounted(() => {
  if (pollTimer) window.clearInterval(pollTimer);
});
</script>

<template>
  <div class="flex flex-col gap-3">
    <div v-if="snapshotBroken" class="rounded-xl border border-danger-edge border-l-[3px] bg-danger-surface px-5 py-4">
      <div class="text-[12.5px] font-bold text-danger-ink">快照记录已损坏</div>
      <div class="mt-1 text-[12px] leading-[1.6] text-danger-ink">自动恢复不可用。请从 ~/.vibeone/data/usage/clients/backups/ 手工取回配置文件,删除 ~/.vibeone/data/usage/clients/original/manifest.json 后重新接管。</div>
    </div>
    <div v-if="drifted && !suspended" class="rounded-xl border border-warn border-l-[3px] bg-warn-tint px-5 py-4">
      <div class="text-[12.5px] font-bold text-warn-ink">配置被外部修改</div>
      <div class="mt-1 text-[12px] leading-[1.6] text-warn-ink">配置文件与接管预期不一致(可能被外部配置管理工具或手工编辑改动)。</div>
      <div v-if="driftText" class="mt-0.5 text-[12px] leading-[1.6] text-warn-ink">被改动的项：<span class="font-num">{{ driftText }}</span></div>
      <div class="mt-2.5 flex flex-wrap gap-2">
        <Button variant="primary" size="sm" :disabled="busy" @click="handleReapply">重新应用</Button>
        <Button variant="default" size="sm" :disabled="busy" @click="handleDisable">停用接管</Button>
      </div>
      <!-- 外部改动指向第三方地址时多一个选择:收录为渠道(读不出可收录的草稿时整条不渲染) -->
      <AdoptExistingBar class="mt-2.5" :client-id="clientId" @adopted="handleAdopted" />
    </div>
    <!-- 未接管且没有快照时没有可修的东西，不占一条 -->
    <div v-if="binding?.enabled || snapshotAtText" class="flex flex-wrap items-center gap-3 rounded-xl border border-hairline bg-card px-5 py-3 shadow-soft">
      <span class="icon-[mdi--camera-outline] shrink-0 text-[16px] text-accent-ink"></span>
      <span v-if="snapshotAtText" class="min-w-0 text-[12.5px] text-ink-2">本次接管前快照 <span class="font-num text-ink">{{ snapshotAtText }}</span></span>
      <Button class="ml-auto" variant="secondary" size="sm" :disabled="busy" @click="handleRepair">检测并修复</Button>
    </div>
  </div>
</template>
