<script setup>
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import { REASONING_EFFORT_OPTIONS } from "@/components/clients/clientMeta";
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "@/state/clientBindings";

defineProps({
  clientId: { type: String, required: true },
  integrations: { type: Object, required: true },
  reasoningEffort: { type: String, default: "" },
  saving: { type: Boolean, default: false },
  relayBaseUrl: { type: String, required: true },
});
const emit = defineEmits(["integration-change", "reasoning-change", "copy-relay-url"]);
</script>

<template>
  <section class="rounded-lg border border-hairline bg-canvas p-4">
    <div class="flex flex-col gap-2">
      <div class="font-num text-[9px] font-bold tracking-[0.16em] text-ink-3">中继地址</div>
      <button
        type="button"
        class="flex items-center justify-between gap-2 border border-dashed border-hairline px-2.5 py-2 text-left font-num text-[10.5px] text-ink-2 transition-colors hover:border-accent hover:text-accent-ink"
        title="点击复制"
        @click="emit('copy-relay-url')"
      >
        <span class="truncate">{{ relayBaseUrl }}</span><span class="shrink-0">⧉</span>
      </button>
    </div>

    <div v-if="clientId === CLIENT_CLAUDE_CODE" class="mt-4 flex flex-col gap-1 border-t border-hairline pt-3">
      <div class="mb-1 font-num text-[9px] font-bold tracking-[0.16em] text-ink-3">联动</div>
      <Switch compact :enabled="integrations.desktopApp" :busy="saving" label="Claude 桌面 App" description="接管启用且服务运行时,将桌面 App 切到本地网关;需重启 Claude 桌面 App 生效。" @change="(next) => emit('integration-change', 'desktopApp', next)" />
      <Switch compact :enabled="integrations.vscodeExtension" :busy="saving" label="VS Code 扩展" description="接管启用且服务运行时写入扩展标记;关闭仅移除本应用写入的标记。" @change="(next) => emit('integration-change', 'vscodeExtension', next)" />
      <Switch compact :enabled="integrations.skipOnboarding" :busy="saving" label="跳过首次引导" description="写入引导完成标记,跳过 Claude Code 首次引导;关闭不回收标记。" @change="(next) => emit('integration-change', 'skipOnboarding', next)" />
    </div>

    <div v-if="clientId === CLIENT_CODEX" class="mt-4 flex flex-col gap-1.5 border-t border-hairline pt-3">
      <div class="font-num text-[9px] font-bold tracking-[0.16em] text-ink-3">推理强度</div>
      <Select :model-value="reasoningEffort" :options="REASONING_EFFORT_OPTIONS" aria-label="推理强度" @update:model-value="(effort) => emit('reasoning-change', effort)" />
    </div>
  </section>
</template>
