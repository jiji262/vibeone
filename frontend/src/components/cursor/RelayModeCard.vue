<script setup>
import Switch from "@/components/ui/Switch.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, saveRoutingMode } from "@/state/appState";
import { computed } from "vue";

const message = useMessage();

// 正向语义:开 = 经本机中继(走你自己的渠道),关 = 不经过中继(upstream 模式)。
// 与接管客户端的「接管」开关极性一致,避免同一列表里两个开关一个开着算好、一个开着算坏。
const viaRelay = computed(() => appState.routingMode !== "upstream");

async function handleChange(enabled) {
  if (!enabled) {
    const confirmed = await showModal({
      title: "为 Grok Build 关闭中继",
      // 「直连官方」要等真机验证：关中继不还原 Cursor 账号，官方可能拒绝占位 token（upstream/client.go）。
      content: "关闭后 Grok Build 不再经过本机中继，你配置的模型会从 Grok Build 里消失；不影响 Claude Code 与 Codex。",
      confirmText: "仍要关闭",
    });
    if (!confirmed) return;
  }
  const result = await saveRoutingMode(enabled ? "local" : "upstream");
  if (!result.ok) {
    await showModal({ title: "切换失败", content: String(result.error || "服务错误"), showCancel: false });
    return;
  }
  message.success(enabled ? "Grok Build 已切回本机中继" : "Grok Build 不再经过本机中继");
}
</script>

<template>
  <section
    class="flex items-center gap-4 rounded-2xl border px-6 py-5 shadow-soft transition-colors"
    :class="viaRelay ? 'border-hairline bg-card' : 'border-warn/50 bg-warn-tint/25'"
  >
    <div class="min-w-0">
      <div class="center-row flex-wrap gap-2 text-[15.5px] font-semibold">
        <span class="size-2 shrink-0 rounded-full" :class="viaRelay ? 'bg-accent' : 'bg-warn'"></span>
        <span>经本机中继</span>
        <span v-if="!viaRelay" class="rounded-badge border border-warn/40 bg-warn-tint px-2.5 py-0.5 text-[12px] font-semibold text-warn-ink">已关闭 —— Grok Build 不经过中继</span>
      </div>
      <p class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2">
        开启时 Grok Build 的模型请求经本机中继发往你的渠道；关闭后不经过中继，你配置的模型会从 Grok Build 里消失。仅影响 Grok Build。
      </p>
    </div>
    <Switch
      bare
      class="ml-auto"
      label="经本机中继"
      :enabled="viaRelay"
      :disabled="appState.configSaving"
      @change="handleChange"
    />
  </section>
</template>
