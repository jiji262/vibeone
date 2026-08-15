<script setup>
import Switch from "@/components/ui/Switch.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, saveRoutingMode } from "@/state/appState";
import { computed } from "vue";

const message = useMessage();

// 正向语义:开 = 经本地中继(走你自己的渠道),关 = 旁路直连官方。
// 与接管客户端的「接管」开关极性一致,避免同一列表里两个开关一个开着算好、一个开着算坏。
const viaRelay = computed(() => appState.routingMode !== "upstream");

async function handleChange(enabled) {
  if (!enabled) {
    const confirmed = await showModal({
      title: "关闭本地中继",
      content: "关闭后 Cursor 将绕过本地渠道池、直连官方上游，你配置的模型在 Cursor 里会全部消失。\n仅影响 Cursor，不影响 Claude 与 Codex。",
      confirmText: "仍要关闭",
    });
    if (!confirmed) return;
  }
  const result = await saveRoutingMode(enabled ? "local" : "upstream");
  if (!result.ok) {
    await showModal({ title: "切换失败", content: String(result.error || "服务错误"), showCancel: false });
    return;
  }
  message.success(enabled ? "Cursor 已切回本地中继" : "Cursor 已旁路，直连官方上游");
}
</script>

<template>
  <section class="flex items-center gap-4 rounded-2xl bg-card px-6 py-[18px] shadow-card">
    <div class="min-w-0">
      <div class="text-[15px] font-semibold">
        经本地中继
        <span v-if="!viaRelay" class="ml-2 text-[13.5px] font-medium text-warn-ink">已关闭 —— Cursor 正直连官方上游</span>
      </div>
      <p class="mt-1 text-[13.5px] leading-[1.65] text-ink-2">
        开启时 Cursor 的模型请求走本机代理和你自己的渠道；关闭则绕过本地、直连官方，本地模型全部失效。仅影响 Cursor。
      </p>
    </div>
    <Switch
      bare
      class="ml-auto"
      label="经本地中继"
      :enabled="viaRelay"
      :disabled="appState.configSaving"
      @change="handleChange"
    />
  </section>
</template>
