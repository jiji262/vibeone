<script setup>
import Button from "@/components/ui/Button.vue";
import { showModal } from "@/composables/useModal";
import { getLocalAccountStatus } from "@/services/clientApi";
import { appState, discoverProviderModels, saveProviderAt, toUserError } from "@/state/appState";
import { Browser } from "@wailsio/runtime";
import dayjs from "dayjs";
import { computed, onMounted, ref, watch } from "vue";
import { useRouter } from "vue-router";

const emit = defineEmits(["state"]);
const router = useRouter();

// account 是契约的 LocalAccountStatus(codex + claude 两半),不含任何 token 原文。
const account = ref(null);
const checking = ref(false);
const enabling = ref(false);

// 「已启用」态由前端自行判定(契约消费约定 7):providers 中存在 local-codex Provider。
const localProviderIndex = computed(() =>
  appState.providers.findIndex((provider) => provider.credentialSource === "local-codex"),
);
const codex = computed(() => account.value?.codex ?? null);
const claude = computed(() => account.value?.claude ?? null);
// 卡片五态:已启用+健康 > 已启用+失效(渠道已入池但本机登录态失效,需保留恢复入口)
// > 失效(expired/invalidated 同呈现)> 可用 > 未登录。
const cardState = computed(() => {
  const status = codex.value?.status || "not-logged-in";
  if (localProviderIndex.value >= 0) {
    return status === "ok" ? "enabled" : "enabled-invalid";
  }
  if (status === "expired" || status === "invalidated") return "invalid";
  return status === "ok" ? "ok" : "not-logged-in";
});
const expiresText = computed(() => {
  const unix = Number(codex.value?.expiresAtUnix || 0);
  return unix > 0 ? dayjs(unix * 1000).format("YYYY-MM-DD") : "";
});
// 「已启用」态展示最近调用时间(设计 spec §6.1);无记录时展示「暂无调用」。
const lastCallText = computed(() => {
  const last = Number(account.value?.codexLastRequestUnix || 0);
  if (!last) return "暂无调用";
  const seconds = Math.max(0, Math.floor(Date.now() / 1000) - last);
  if (seconds < 60) return `最近调用:${seconds} 秒前`;
  if (seconds < 3600) return `最近调用:${Math.floor(seconds / 60)} 分钟前`;
  if (seconds < 86400) return `最近调用:${Math.floor(seconds / 3600)} 小时前`;
  return `最近调用:${Math.floor(seconds / 86400)} 天前`;
});
// 检测到的 Claude 账号标签:邮箱 + 组织名/组织类型,均缺失时兜底「未知账号」(B2)。
const claudeAccountLabel = computed(() => {
  const email = claude.value?.email || "";
  const org = claude.value?.organizationName || claude.value?.organizationType || "";
  if (email && org) return `${email} · ${org}`;
  return email || org || "未知账号";
});
const spineClass = computed(() => {
  if (cardState.value === "enabled") return "bg-ok";
  if (cardState.value === "invalid" || cardState.value === "enabled-invalid") return "bg-danger";
  return "bg-edge-strong";
});

// 父组件(ModelConfig)用该状态决定空态块显隐,避免「卡片 + 空态」同屏。
watch(cardState, (value) => emit("state", value), { immediate: true });

// 「重新检测」= 再调一次 GetLocalAccountStatus(方法内部即重新 Load,契约消费约定 7)。
async function refresh() {
  checking.value = true;
  try {
    account.value = await getLocalAccountStatus();
  } catch (_error) {
    // 探测失败按未登录零值展示,不打断页面。
  } finally {
    checking.value = false;
  }
}

// 启用为渠道:构造 local-codex 草稿 → 私有端点模型发现 → 全部启用入池。
async function handleEnable() {
  if (enabling.value) return;
  enabling.value = true;
  try {
    const draft = {
      displayName: "本机 Codex 账号",
      type: "openai",
      credentialSource: "local-codex",
      baseURL: "https://chatgpt.com/backend-api/codex",
      apiKey: "",
    };
    const discovery = await discoverProviderModels(draft);
    const models = (Array.isArray(discovery?.models) ? discovery.models : [])
      .map((option) => ({ modelID: option.id, displayName: option.displayName || option.id, enabled: true }));
    if (models.length === 0) {
      await showModal({ title: "启用失败", content: "私有端点未返回可用模型,请稍后重试。", showCancel: false });
      return;
    }
    const result = await saveProviderAt(-1, { ...draft, models });
    if (!result.ok) {
      await showModal({ title: "启用失败", content: result.error, showCancel: false });
    }
  } catch (error) {
    await showModal({ title: "启用失败", content: toUserError(error), showCancel: false });
  } finally {
    enabling.value = false;
  }
}

function openEditor() {
  if (localProviderIndex.value < 0) return;
  router.push({ path: "/model-editor", query: { index: String(localProviderIndex.value) } });
}

async function handleOpenConsole() {
  try {
    await Browser.OpenURL("https://console.anthropic.com/settings/keys");
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

// 拿到 Console API Key 后直接跳到新增 Anthropic Provider 的编辑器,免去用户自己回列表页找预设。
function handleAddAnthropicProvider() {
  router.push({ path: "/model-editor", query: { index: "-1", type: "anthropic" } });
}

onMounted(refresh);
</script>

<template>
  <div class="relative mb-4 border border-edge-strong bg-surface pb-4 pl-[28px] pr-6 pt-[15px] shadow-print">
    <div class="absolute bottom-0 left-0 top-0 w-[3px]" :class="spineClass"></div>
    <div class="flex flex-wrap items-center gap-[13px]">
      <div class="grid size-[34px] shrink-0 place-items-center border border-edge bg-surface-base">
        <span class="icon-[bxl--openai] text-[16px]"></span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[14px] font-bold">本机 Codex 账号</div>
        <div v-if="cardState === 'not-logged-in'" class="mt-px text-[11px] text-ink-faint">未检测到本机 Codex 登录;在终端执行 codex login 后点「重新检测」。</div>
        <div v-else-if="cardState === 'invalid'" class="mt-px text-[11px] text-danger-soft">登录态已失效;在终端重新执行 codex login 后点「重新检测」。</div>
        <div v-else-if="cardState === 'enabled-invalid'" class="mt-px text-[11px] text-danger-soft">该渠道已启用,但本机登录态已失效;在终端重新执行 codex login 后点「重新检测」,失效期间的请求会返回 401。</div>
        <div v-else-if="cardState === 'enabled'" class="mt-px truncate font-num text-[10.5px] text-ink-faint">{{ lastCallText }}</div>
        <div v-else class="mt-px truncate font-num text-[10.5px] text-ink-faint">
          {{ codex?.planType || "unknown" }}<template v-if="expiresText"> · 令牌至 {{ expiresText }}</template>
        </div>
      </div>
      <div class="ml-auto flex shrink-0 items-center gap-2">
        <Button v-if="cardState === 'ok'" variant="primary" :disabled="enabling" @click="handleEnable">{{ enabling ? "正在拉取模型..." : "启用为渠道" }}</Button>
        <Button v-else-if="cardState === 'enabled' || cardState === 'enabled-invalid'" variant="default" @click="openEditor">进入编辑器</Button>
        <Button v-if="cardState !== 'enabled'" variant="default" :disabled="checking" @click="refresh">重新检测</Button>
      </div>
    </div>
    <div v-if="claude?.detected" class="mt-2.5 border-t border-edge-soft pt-2.5 text-[11.5px] leading-5 text-ink-mute">
      <div>已登录 Claude Code:{{ claudeAccountLabel }}。Claude 订阅额度不支持第三方中继,请使用 Console API Key。</div>
      <div class="mt-1 text-[10.5px] text-ink-faint">以上仅表示本机曾登录 Claude Code,不代表登录态当前仍有效;若已登出,请忽略本提示。</div>
      <div class="mt-1.5 flex flex-wrap items-center gap-2">
        <button type="button" class="border border-edge px-1.5 py-[1px] text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleOpenConsole">前往控制台 ↗</button>
        <button type="button" class="border border-edge px-1.5 py-[1px] text-[11px] font-semibold text-ink-mute transition-colors hover:border-edge-ink hover:text-ink" @click="handleAddAnthropicProvider">去添加 Anthropic 渠道</button>
      </div>
    </div>
  </div>
</template>
