<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { useMessage } from "@/composables/useMessage";
import { getNetworkProxySettings, setNetworkProxySettings } from "@/services/clientApi";
import { appState, toUserError } from "@/state/appState";
import {
  NET_PROXY_MODE_DIRECT,
  NET_PROXY_MODE_MANUAL,
  NET_PROXY_MODE_SYSTEM,
  networkProxySettingsChanged,
  normalizeNetworkProxySettings,
  shouldSuggestManualForPac,
} from "@/state/netProxy";
import { computed, onMounted, reactive, ref } from "vue";

// 设置页「网络」小节:全局出站代理。默认跟随系统,与没有这项设置时完全一致。
// 设置存在 ~/.vibeone/data/network.json(不进 config.yaml),只在启动与保存时读写。
const message = useMessage();

const MODE_OPTIONS = [
  { label: "跟随系统", value: NET_PROXY_MODE_SYSTEM },
  { label: "手动", value: NET_PROXY_MODE_MANUAL },
  { label: "直连", value: NET_PROXY_MODE_DIRECT },
];

const saved = ref(normalizeNetworkProxySettings());
const draft = reactive(normalizeNetworkProxySettings());
// 读取失败时保持禁用,免得在不知道当前设置的情况下覆盖它。
const loaded = ref(false);
const saving = ref(false);
const errorText = ref("");

const dirty = computed(() => networkProxySettingsChanged(saved.value, draft));
const pacHint = computed(() => shouldSuggestManualForPac(draft.mode, appState));

function applySaved(raw) {
  const settings = normalizeNetworkProxySettings(raw);
  saved.value = settings;
  draft.mode = settings.mode;
  draft.url = settings.url;
}

onMounted(async () => {
  try {
    applySaved(await getNetworkProxySettings());
    loaded.value = true;
  } catch (error) {
    errorText.value = toUserError(error);
  }
});

async function handleSave() {
  if (!loaded.value || saving.value || !dirty.value) return;
  saving.value = true;
  errorText.value = "";
  try {
    applySaved(await setNetworkProxySettings({ mode: draft.mode, url: draft.url }));
    message.success("网络设置已保存");
  } catch (error) {
    errorText.value = toUserError(error);
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <section class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-3.5">
      <span class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">04</span>
      <h2 class="text-[15px] font-semibold text-ink">网络</h2>
    </div>
    <div class="flex h-[56px] items-center gap-4 px-6">
      <span class="text-[13.5px] text-ink-2">出站代理</span>
      <SegmentedControl
        v-model="draft.mode"
        class="ml-auto"
        :options="MODE_OPTIONS"
        :disabled="!loaded || saving"
        aria-label="出站代理"
      />
    </div>
    <div v-if="draft.mode === NET_PROXY_MODE_MANUAL" class="flex h-[54px] items-center gap-4 border-t border-hairline px-6">
      <span class="shrink-0 text-[13.5px] text-ink-2">代理地址</span>
      <div class="ml-auto w-[280px]">
        <Input
          v-model="draft.url"
          size="sm"
          mono
          placeholder="127.0.0.1:7890 或 socks5://127.0.0.1:7891"
          :disabled="!loaded || saving"
          :invalid="Boolean(errorText)"
        />
      </div>
    </div>
    <p class="border-t border-hairline px-6 py-3 text-[12.5px] leading-[1.6] text-ink-2">
      作用于 VibeOne 自己发出的请求：渠道请求（含本机 Codex 账号）、模型列表与测速、联网搜索与网页抓取、转发给 Grok Build 官方的请求、Grok Build 账号的请求、检查更新与检查价格表、拉取社区价格表、确认年度回顾的临时链接能不能打开，以及转发到你原来配置的 OTel 导出地址。选「手动」时经由你填写的代理，选「直连」时一律直连，环境变量与系统里的代理都不用。本机地址始终直连；Grok Build 未被本机接管、直接放行的连接，以及临时链接用的 cloudflared，不受这项设置影响。暂不支持带账号密码的代理地址。
    </p>
    <p v-if="pacHint" class="border-t border-hairline bg-warn-tint px-6 py-3 text-[12.5px] leading-[1.6] text-warn-ink">
      系统设置了自动代理配置（PAC），VibeOne 不解析 PAC，目前按直连处理；需要走代理时请选「手动」。
    </p>
    <p v-if="errorText" class="border-t border-hairline bg-danger-surface px-6 py-3 text-[12.5px] leading-[1.6] text-danger-ink">
      {{ errorText }}
    </p>
    <div class="flex items-center justify-end gap-3 border-t border-hairline bg-foot px-6 py-3.5">
      <Button variant="primary" size="sm" :disabled="!loaded || !dirty || saving" @click="handleSave">
        {{ saving ? "保存中..." : "保存" }}
      </Button>
    </div>
  </section>
</template>
