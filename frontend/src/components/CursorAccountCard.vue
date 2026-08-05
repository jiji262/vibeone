<script setup>
import Button from "@/components/ui/Button.vue";
import { showModal } from "@/composables/useModal";
import {
  disconnectCursorAccount,
  getCursorAccountStatus,
  startCursorAccountLogin,
} from "@/services/clientApi";
import { toUserError } from "@/state/appState";
import { computed, onMounted, onUnmounted, ref } from "vue";

const cursorAccountStatus = ref({
  state: "signed_out",
  authId: "",
  email: "",
  error: "",
});
const cursorAccountBusy = ref(false);
let cursorAccountTimer = null;

const cursorAccountSignedIn = computed(
  () => cursorAccountStatus.value.state === "signed_in",
);
const cursorAccountWaiting = computed(
  () => cursorAccountStatus.value.state === "waiting",
);
const cursorAccountStateText = computed(() => {
  if (cursorAccountSignedIn.value) return "已经登录";
  if (cursorAccountWaiting.value) return "等待浏览器登录";
  return "未连接";
});

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
  });
}

async function refreshCursorAccountStatus() {
  cursorAccountStatus.value = await getCursorAccountStatus();
}

async function handleCursorAccountLogin() {
  cursorAccountBusy.value = true;
  try {
    cursorAccountStatus.value = await startCursorAccountLogin();
  } catch (error) {
    await showActionError("登录失败", toUserError(error));
    await refreshCursorAccountStatus().catch(() => {});
  } finally {
    cursorAccountBusy.value = false;
  }
}

async function handleCursorAccountDisconnect() {
  const confirmed = await showModal({
    title: "退出登录",
    content: "只会退出 CursorHub 中的 Cursor 账号，不会退出 Cursor 客户端。是否继续？",
    confirmText: "退出登录",
    cancelText: "取消",
    showCancel: true,
  });
  if (!confirmed) return;

  cursorAccountBusy.value = true;
  try {
    cursorAccountStatus.value = await disconnectCursorAccount();
  } catch (error) {
    await showActionError("退出登录失败", toUserError(error));
  } finally {
    cursorAccountBusy.value = false;
  }
}

onMounted(async () => {
  await refreshCursorAccountStatus().catch(() => {});
  cursorAccountTimer = window.setInterval(() => {
    if (cursorAccountWaiting.value) {
      void refreshCursorAccountStatus().catch(() => {});
    }
  }, 1500);
});

onUnmounted(() => {
  if (cursorAccountTimer) {
    window.clearInterval(cursorAccountTimer);
    cursorAccountTimer = null;
  }
});
</script>

<template>
  <div class="flex flex-col border border-edge-strong bg-surface px-[22px] py-5 shadow-print">
    <div class="flex items-center justify-between gap-3">
      <div class="flex min-w-0 items-center gap-2.5">
        <h2 class="whitespace-nowrap text-[15px] font-bold text-white">Cursor 控制面账号</h2>
        <span class="shrink-0 border border-edge px-2 py-[2px] text-[11px] text-ink-mute">
          {{ cursorAccountStateText }}
        </span>
      </div>
    </div>
    <div
      v-if="cursorAccountSignedIn && (cursorAccountStatus.email || cursorAccountStatus.authId)"
      class="mt-1.5 truncate font-num text-[12px] text-ink"
    >
      {{ cursorAccountStatus.email || cursorAccountStatus.authId }}
    </div>
    <div class="mt-1.5 text-[12.5px] leading-6 text-ink-mute">
      独立用于插件、Skills 和 MCP；不会改变 Cursor 客户端当前账号
    </div>
    <div v-if="cursorAccountWaiting" class="mt-1 text-[12px] text-warn">
      请在浏览器完成登录，完成后返回 Cursor 重新打开插件市场
    </div>
    <div v-if="cursorAccountStatus.error" class="mt-1 break-all text-[12px] text-danger-soft">
      {{ cursorAccountStatus.error }}
    </div>
    <div class="mt-auto pt-3">
      <Button
        v-if="cursorAccountSignedIn"
        :disabled="cursorAccountBusy"
        @click="handleCursorAccountDisconnect"
      >
        退出登录
      </Button>
      <Button
        v-else
        variant="primary"
        :disabled="cursorAccountBusy || cursorAccountWaiting"
        @click="handleCursorAccountLogin"
      >
        {{ cursorAccountWaiting ? "等待登录..." : "登录 Cursor →" }}
      </Button>
    </div>
  </div>
</template>
