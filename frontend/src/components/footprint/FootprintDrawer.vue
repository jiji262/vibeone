<script setup>
// 「VibeOne 改过的地方」抽屉:设置页、激活页、中继页提示条共用。状态由 Go 侧算好
// (internal/client/footprint.go),打开时实时读一次,不读配置、不触发证书探针。
// 证书移除会弹系统授权框,只放单独按钮,绝不随「全部还原」执行(internal/client/restore_all.go)。
// 确认与结果都在抽屉里内联显示:全局 Modal(z-999)与提示条(z-1000)都压在抽屉(z-9999)下面。
// 界面缓存目录与指南页脚第 5 步同一来源:macOS 按 bundle id(build/darwin/Info.plist);
// Windows 是 Wails v3 WebviewUserDataPath 为空时的默认值 %APPDATA%\[BinaryName.exe]。
import Button from "@/components/ui/Button.vue";
import Drawer from "@/components/ui/Drawer.vue";
import { removeCursorCA } from "@/services/clientApi";
import { appState, syncCursorCAStatus, syncServiceState, toUserError } from "@/state/appState";
import { footprintStore } from "@/state/footprintStore";
import { certRow, footprintRows, otelRows, removeCertModal, restoreAllModal } from "@/state/managedFootprint";
import { isWindows } from "@/utils/isWindows";
import { computed, ref, watch } from "vue";

const props = defineProps({ visible: { type: Boolean, default: false } });
const emit = defineEmits(["close"]);

const store = footprintStore.state;
const TONE_DOT_CLASS = { ok: "bg-accent", warn: "bg-warn", danger: "bg-danger", idle: "bg-dot" };
const WEBVIEW_DIR_MAC = "~/Library/WebKit/com.vibeone.app";
const WEBVIEW_DIR_WINDOWS = "%APPDATA%\\VibeOne.exe";
const SECTION_TITLE = "font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-2";
const ROW = "flex items-start gap-3 border-t border-hairline py-2.5 first:border-t-0";

// confirming:等待确认的动作 { modal, run };notice:上一次动作的结果 { danger, text }。
const confirming = ref(null);
const notice = ref(null);
const certBusy = ref(false);

const rows = computed(() => footprintRows(store.footprint));
const usageRows = computed(() => otelRows(store.footprint));
const caState = computed(() => store.footprint?.cursorCAState || appState.cursorCAStatus?.state || "");
const cert = computed(() => certRow(caState.value));
const busy = computed(() => store.busy || certBusy.value);
const webviewDir = computed(() => (isWindows.value ? WEBVIEW_DIR_WINDOWS : WEBVIEW_DIR_MAC));
const noPending = computed(() => Boolean(store.footprint) && !store.footprint.pending);

watch(() => props.visible, (visible) => {
  if (!visible) return;
  confirming.value = null;
  notice.value = null;
  void footprintStore.refresh();
}, { immediate: true });

function askRestore(disableBindings) {
  notice.value = null;
  const modal = restoreAllModal({ disableBindings, running: appState.serviceRunning, isWindows: isWindows.value });
  confirming.value = { modal, run: () => runRestore(disableBindings) };
}

function askRemoveCert() {
  notice.value = null;
  confirming.value = { modal: removeCertModal(isWindows.value), run: runRemoveCert };
}

async function confirmPending() {
  const action = confirming.value;
  confirming.value = null;
  if (action) await action.run();
}

async function runRestore(disableBindings) {
  const result = await footprintStore.restoreAll({ disableBindings });
  if (!result) return;
  void syncServiceState().catch(() => {});
  if (result.ok) {
    notice.value = { danger: false, text: disableBindings ? "卸载前清理已完成" : "已全部还原" };
    return;
  }
  notice.value = { danger: true, text: result.error };
}

async function runRemoveCert() {
  certBusy.value = true;
  try {
    await removeCursorCA();
    notice.value = { danger: false, text: "证书已移除" };
  } catch (error) {
    notice.value = { danger: true, text: toUserError(error) };
  } finally {
    await syncCursorCAStatus();
    await footprintStore.refresh();
    certBusy.value = false;
  }
}

// 证书状态是缓存值,本次还没探测过时由用户点一次「检测」(与 Cursor 页同一次探测)。
async function probeCert() {
  certBusy.value = true;
  try {
    await syncCursorCAStatus();
    await footprintStore.refresh();
  } finally {
    certBusy.value = false;
  }
}
</script>

<template>
  <Drawer :visible="visible" kicker="本机文件" title="VibeOne 改过的地方" @close="emit('close')">
    <p class="text-[13.5px] leading-[1.65] text-ink-2 [text-wrap:pretty]">下面是 VibeOne 在这台电脑上改过的地方，打开时实时读取，不读配置文件。</p>

    <div v-if="confirming" class="mt-4 rounded-xl border border-hairline-strong bg-well/45 px-4 py-3.5" role="alertdialog">
      <div class="text-[14px] font-semibold">{{ confirming.modal.title }}</div>
      <p class="mt-1.5 whitespace-pre-line text-[13px] leading-[1.65] text-ink-1 [text-wrap:pretty]">{{ confirming.modal.content }}</p>
    </div>
    <div
      v-else-if="notice"
      class="mt-4 rounded-xl border px-4 py-3 text-[13px] leading-[1.6] [text-wrap:pretty]"
      :class="notice.danger ? 'border-danger-edge bg-danger-surface text-danger-ink' : 'border-hairline bg-well text-ink-1'"
      :role="notice.danger ? 'alert' : 'status'"
    >{{ notice.text }}</div>
    <div v-if="store.error" class="mt-4 rounded-xl border border-danger-edge bg-danger-surface px-4 py-3 text-[13px] text-danger-ink" role="alert">{{ store.error }}</div>

    <h3 class="mt-6" :class="SECTION_TITLE">全部还原会处理</h3>
    <p v-if="!store.footprint" class="mt-2 text-[13px] text-ink-2">{{ store.loading ? "读取中..." : "没有读到清单。" }}</p>
    <ul v-else class="mt-2.5 overflow-hidden rounded-xl border border-hairline bg-well/25 px-4">
      <li v-for="row in rows" :key="row.id" :class="ROW">
        <span class="mt-[7px] size-[6px] shrink-0 rounded-full" :class="TONE_DOT_CLASS[row.tone]"></span>
        <span class="w-[168px] shrink-0 text-[13.5px]">{{ row.label }}</span>
        <span class="min-w-0 flex-1 text-[13px] leading-[1.55] text-ink-2">{{ row.text }}</span>
      </li>
    </ul>
    <p v-if="noPending" class="mt-2 text-[12.5px] text-ink-2">没有检测到需要还原的改动。</p>

    <h3 class="mt-6" :class="SECTION_TITLE">需要单独处理</h3>
    <ul class="mt-2.5 overflow-hidden rounded-xl border border-hairline bg-well/25 px-4">
      <li :class="ROW">
        <span class="w-[168px] shrink-0 pt-[5px] text-[13.5px]">本机根证书</span>
        <span class="min-w-0 flex-1 pt-[5px] text-[13px] text-ink-2">{{ cert.text }}</span>
        <Button v-if="cert.canRemove" variant="secondary" size="sm" :disabled="busy || Boolean(confirming)" @click="askRemoveCert">移除证书</Button>
        <Button v-else-if="!caState" variant="secondary" size="sm" :disabled="busy" @click="probeCert">检测</Button>
      </li>
      <li v-for="row in usageRows" :key="row.id" :class="ROW">
        <span class="w-[168px] shrink-0 text-[13.5px]">{{ row.label }}</span>
        <span class="min-w-0 flex-1 text-[13px] text-ink-2">{{ row.text }}</span>
      </li>
      <li :class="ROW">
        <span class="w-[168px] shrink-0 text-[13.5px]">数据目录</span>
        <span class="min-w-0 flex-1 text-[13px] text-ink-2">
          <span class="block break-all font-num text-[12.5px] text-ink-1">{{ store.footprint?.dataDir || "~/.vibeone" }}</span>
          <span class="block">配置、Key、证书与用量数据</span>
        </span>
      </li>
      <li :class="ROW">
        <span class="w-[168px] shrink-0 text-[13.5px]">界面缓存目录</span>
        <span class="min-w-0 flex-1 text-[13px] text-ink-2">
          <span class="block break-all font-num text-[12.5px] text-ink-1">{{ webviewDir }}</span>
          <span class="block">里面有一份配置副本（含 Key）</span>
        </span>
      </li>
    </ul>
    <p class="mt-2 text-[12.5px] leading-[1.6] text-ink-2 [text-wrap:pretty]">移除证书会弹出系统授权，只在你点击时执行。用量统计的导出设置由用量统计自己管理，全部还原不会改动。卸载时，数据目录与界面缓存目录要在退出 VibeOne 后自己删除。</p>

    <template #footer>
      <template v-if="confirming">
        <Button :variant="confirming.modal.danger ? 'danger' : 'primary'" :disabled="busy" @click="confirmPending">{{ confirming.modal.confirmText }}</Button>
        <Button variant="secondary" @click="confirming = null">取消</Button>
      </template>
      <template v-else>
        <Button variant="primary" :disabled="busy" @click="askRestore(false)">{{ store.busy ? "处理中..." : "全部还原" }}</Button>
        <Button variant="secondary" :disabled="busy" @click="askRestore(true)">卸载前清理</Button>
      </template>
    </template>
  </Drawer>
</template>
