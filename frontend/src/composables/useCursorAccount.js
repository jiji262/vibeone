// Cursor 账号登录态:原先挂在侧栏底部,随「客户端各自成页」搬进 Cursor 页。
// 这个登录态只喂 Cursor 控制面路由(插件市场 / Skills / MCP 注册表),
// 未登录时那些请求走 404 兜底,模型中继不受影响。
import { showModal } from "@/composables/useModal";
import {
  disconnectCursorAccount,
  getCursorAccountStatus,
  startCursorAccountLogin,
} from "@/services/clientApi";
import { toUserError } from "@/state/appState";
import { computed, onMounted, onUnmounted, ref } from "vue";

const WAITING_POLL_INTERVAL_MS = 5000;

export function useCursorAccount() {
  const account = ref({ state: "signed_out", authId: "", email: "", error: "" });
  const busy = ref(false);
  let waitTimer = null;

  const signedIn = computed(() => account.value.state === "signed_in");
  const waiting = computed(() => account.value.state === "waiting");
  const name = computed(() => {
    if (signedIn.value) return account.value.email || account.value.authId || "Grok Build 账号";
    return waiting.value ? "等待浏览器完成登录" : "未连接账号";
  });
  const initial = computed(() => (name.value[0] || "?").toUpperCase());

  async function refresh() {
    try {
      account.value = await getCursorAccountStatus();
    } catch (_error) {
      // 状态拉取失败保持上次值,不打断页面。
    }
  }

  async function toggle() {
    if (busy.value) return;
    // 等待态点击是「我登完了，去查一下」，不该再开一次浏览器。
    if (waiting.value) {
      await refresh();
      return;
    }
    busy.value = true;
    try {
      if (signedIn.value) {
        const confirmed = await showModal({
          title: "退出登录",
          content: "只会退出 VibeOne 中保存的 Grok Build 账号，不会退出 Grok Build 客户端本身。是否继续？",
          confirmText: "退出登录",
        });
        if (!confirmed) return;
        account.value = await disconnectCursorAccount();
        return;
      }
      account.value = await startCursorAccountLogin();
    } catch (error) {
      await showModal({ title: "操作失败", content: toUserError(error), showCancel: false });
      await refresh();
    } finally {
      busy.value = false;
    }
  }

  onMounted(() => {
    void refresh();
    waitTimer = window.setInterval(() => {
      if (waiting.value) void refresh();
    }, WAITING_POLL_INTERVAL_MS);
  });

  onUnmounted(() => {
    if (waitTimer) window.clearInterval(waitTimer);
  });

  return { account, busy, signedIn, waiting, name, initial, refresh, toggle };
}
