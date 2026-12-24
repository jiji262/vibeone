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
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-2.5 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="icon-[mdi--transit-connection-variant] text-[18px] text-accent-ink" aria-hidden="true"></span>
      <h3 class="text-[15.5px] font-semibold">接入方式</h3>
    </div>

    <div class="flex flex-1 flex-col justify-between gap-4 px-6 py-5">
      <!-- keep-all:只在逗号 / 空格处折行，不把「插件」拆到下一行；放不下时 anywhere 兜底 -->
      <p class="text-[13.5px] leading-[1.65] text-ink-2 [word-break:keep-all] [overflow-wrap:anywhere]">
        Grok Build 的模型请求经本机代理转发，不改 Grok Build 的程序文件，也不装插件。
      </p>

      <div class="divide-y divide-hairline overflow-hidden rounded-xl border border-hairline bg-well/45">
        <div class="flex flex-wrap items-center gap-3 px-4 py-3">
          <span class="w-[72px] shrink-0 text-[13px] text-ink-2">代理地址</span>
          <button
            type="button"
            class="center-row h-[30px] gap-2 rounded-md border border-hairline bg-card px-3 font-num text-[13px] font-medium text-ink shadow-soft transition-colors hover:border-hairline-strong focus-visible:shadow-ring"
            title="点击复制代理监听地址"
            @click="handleCopy"
          >
            {{ proxyAddr }}<span class="icon-[mdi--content-copy] text-[13px] text-accent-ink"></span>
          </button>
          <span v-if="appState.netProxyUsingSystem" class="center-row gap-1.5 text-[12.5px] text-ink-3">
            <span class="icon-[mdi--wifi] text-[14px] text-accent-ink"></span>已识别系统代理
          </span>
          <span v-else-if="netProxyHint(appState) === 'manual'" class="center-row gap-1.5 text-[12.5px] text-ink-3">
            <span class="icon-[mdi--wifi] text-[14px] text-accent-ink"></span>已使用手动代理
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-3 px-4 py-3">
          <span class="w-[72px] shrink-0 text-[13px] text-ink-2">可用模型</span>
          <span class="font-num text-[13px] font-medium text-ink">{{ projectionText }}</span>
          <button
            type="button"
            class="ml-auto rounded-sm text-[13px] font-medium text-accent-ink transition-colors hover:brightness-110 focus-visible:shadow-ring"
            @click="router.push('/models')"
          >去模型页管理 →</button>
        </div>
      </div>
    </div>
  </section>
</template>
