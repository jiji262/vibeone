<script setup>
import Button from "@/components/ui/Button.vue";
import { showModal } from "@/composables/useModal";
import { getLocalAccountStatus } from "@/services/clientApi";
import { appState, discoverProviderModels, saveProviderAt, toUserError } from "@/state/appState";
import dayjs from "dayjs";
import { computed, onMounted, ref, watch } from "vue";

const emit = defineEmits(["state", "edit", "discover"]);

// account 是本机 Codex 账号状态契约，不含任何 token 原文。
const account = ref(null);
const checking = ref(false);
const enabling = ref(false);

// 「已启用」态由前端自行判定(契约消费约定 7):providers 中存在 local-codex Provider。
const localProviderIndex = computed(() =>
  appState.providers.findIndex((provider) => provider.credentialSource === "local-codex"),
);
const codex = computed(() => account.value?.codex ?? null);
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
const spineClass = computed(() => {
  if (cardState.value === "enabled") return "bg-accent";
  if (cardState.value === "invalid" || cardState.value === "enabled-invalid") return "bg-danger";
  return "bg-hairline-strong";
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

// 添加为渠道:先说明风险 → 构造 local-codex 草稿 → 私有端点模型发现 → 全部启用入池。
async function handleEnable() {
  if (enabling.value) return;
  const confirmed = await showModal({
    title: "把本机 Codex 登录添加为渠道？",
    content: "这不是 OpenAI 公开的 API 用法，频繁调用可能让登录失效，失效期间 Codex 命令行也用不了。",
    confirmText: "添加",
  });
  if (!confirmed) return;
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
      await showModal({ title: "添加失败", content: "私有端点未返回可用模型,请稍后重试。", showCancel: false });
      return;
    }
    const result = await saveProviderAt(-1, { ...draft, models });
    if (!result.ok) {
      await showModal({ title: "添加失败", content: result.error, showCancel: false });
    }
  } catch (error) {
    await showModal({ title: "添加失败", content: toUserError(error), showCancel: false });
  } finally {
    enabling.value = false;
  }
}

function openEditor() {
  if (localProviderIndex.value < 0) return;
  emit("edit", localProviderIndex.value);
}

function discoverModels() {
  if (localProviderIndex.value < 0) return;
  emit("discover", localProviderIndex.value);
}

onMounted(refresh);
</script>

<template>
  <div class="relative overflow-hidden rounded-2xl bg-card px-[22px] py-[18px] shadow-card">
    <div class="absolute inset-y-0 left-0 w-[3px]" :class="spineClass"></div>
    <div class="flex flex-wrap items-center gap-4">
      <div class="grid size-10 shrink-0 place-items-center rounded-xl bg-chip">
        <span class="icon-[mdi--console] text-[18px] text-ink-2"></span>
      </div>
      <div class="min-w-0 flex-1">
        <div class="truncate text-[16.5px] font-semibold">本机 Codex 账号</div>
        <div v-if="cardState === 'not-logged-in'" class="mt-[3px] text-[13px] text-ink-3">未检测到本机 Codex 登录；在终端执行 codex login 后点「重新检测」。</div>
        <div v-else-if="cardState === 'invalid'" class="mt-[3px] text-[13px] text-danger-ink">登录态已失效；在终端重新执行 codex login 后点「重新检测」。</div>
        <div v-else-if="cardState === 'enabled-invalid'" class="mt-[3px] text-[13px] text-danger-ink">该渠道已启用，但本机登录态已失效；失效期间的请求会返回 401。</div>
        <div v-else-if="cardState === 'enabled'" class="mt-[3px] truncate font-num text-[13.5px] text-ink-3">{{ lastCallText }}</div>
        <div v-else class="mt-[3px] truncate font-num text-[13.5px] text-ink-3">
          {{ codex?.planType || "unknown" }}<template v-if="expiresText"> · 令牌至 {{ expiresText }}</template>
        </div>
      </div>
      <div class="ml-auto flex max-w-full flex-wrap items-center gap-2">
        <Button v-if="cardState === 'ok'" variant="primary" size="sm" :disabled="enabling" @click="handleEnable">
          {{ enabling ? "正在拉取模型..." : "添加为渠道（实验）" }}
        </Button>
        <template v-else-if="cardState === 'enabled' || cardState === 'enabled-invalid'">
          <Button variant="secondary" size="sm" @click="discoverModels">
            <span class="icon-[mdi--refresh] text-[14px]"></span>
            获取模型列表
          </Button>
          <Button variant="secondary" size="sm" @click="openEditor">编辑</Button>
        </template>
        <Button v-if="cardState !== 'enabled'" variant="secondary" size="sm" :disabled="checking" @click="refresh">重新检测</Button>
      </div>
    </div>
  </div>
</template>
