<script setup>
import { useMessage } from "@/composables/useMessage";
import { appState } from "@/state/appState";
import { netProxyHint } from "@/state/netProxy";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();
const message = useMessage();

const proxyAddr = computed(() => appState.proxyListenAddr || "127.0.0.1:18080");
const providerCount = computed(() => appState.providers.length);
// Providers 是权威状态，模型数直接由它数，不依赖 ModelAdapters 这份派生投影。
const enabledModelCount = computed(() =>
  appState.providers.reduce((total, provider) => total + provider.models.filter((model) => model.enabled).length, 0));
const projectionText = computed(
  () => `${enabledModelCount.value} 个已启用模型 · 来自 ${providerCount.value} 个渠道`,
);

function handleCopy() {
  copyTextToClipboard(proxyAddr.value);
  message.success(`已复制 ${proxyAddr.value}`);
}
</script>

<template>
  <section class="flex flex-col rounded-2xl bg-card px-6 py-[22px] shadow-card">
    <h3 class="text-[15px] font-semibold">接入方式</h3>
    <!-- keep-all:只在逗号 / 空格处折行，不把「插件」拆到下一行；放不下时 anywhere 兜底 -->
    <p class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2 [word-break:keep-all] [overflow-wrap:anywhere]">
      Cursor 的模型请求经本机代理转发，不改 Cursor 的程序文件，也不装插件。
    </p>

    <div class="mt-4 flex flex-col gap-2.5">
      <div class="flex items-center gap-3">
        <span class="w-[76px] shrink-0 text-[13.5px] text-ink-2">代理地址</span>
        <button
          type="button"
          class="center-row h-[30px] gap-2 rounded bg-well px-3 font-num text-[13.5px] text-ink-1 transition-colors hover:text-ink"
          title="点击复制代理监听地址"
          @click="handleCopy"
        >
          {{ proxyAddr }}<span class="icon-[mdi--content-copy] text-[13px] text-accent-ink"></span>
        </button>
        <span v-if="appState.netProxyUsingSystem" class="center-row gap-1.5 text-[13px] text-ink-3">
          <span class="icon-[mdi--wifi] text-[14px]"></span>已识别系统代理
        </span>
        <span v-else-if="netProxyHint(appState) === 'manual'" class="center-row gap-1.5 text-[13px] text-ink-3">
          <span class="icon-[mdi--wifi] text-[14px]"></span>已使用手动代理
        </span>
      </div>

      <div class="flex items-center gap-3">
        <span class="w-[76px] shrink-0 text-[13.5px] text-ink-2">可用模型</span>
        <span class="font-num text-[13.5px] text-ink-1">{{ projectionText }}</span>
        <button
          type="button"
          class="ml-auto text-[13.5px] text-accent-ink transition-colors hover:brightness-110"
          @click="router.push('/models')"
        >去模型页管理 →</button>
      </div>
    </div>
  </section>
</template>
