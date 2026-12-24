<script setup>
import Button from "@/components/ui/Button.vue";
import { appState, saveProviderAt } from "@/state/appState";
import { canFallbackToChat, switchModelToChat } from "@/state/endpointFallback";
import { computed, ref } from "vue";

// 测速失败行里的端点降级入口（C18）：上游对 /v1/responses 回 404/405 时出现，
// 只有用户点击才改这一个模型的端点并重测；条件不满足时什么都不渲染。
const props = defineProps({
  provider: { type: Object, required: true },
  row: { type: Object, required: true },
  busy: { type: Boolean, default: false },
  // retest(adapter)：用 Models 页的测速队列重测，行内进度与「重测模型」一致。
  retest: { type: Function, required: true },
});

const pending = ref(false);
const error = ref("");
const eligible = computed(() => canFallbackToChat(props.row.adapter, props.row.result));
const disabled = computed(() => props.busy || pending.value || appState.configSaving);

async function handleSwitch() {
  if (disabled.value) return;
  pending.value = true;
  error.value = "";
  try {
    const result = await switchModelToChat(props.provider, props.row.adapter, {
      providers: appState.providers,
      save: saveProviderAt,
      retest: props.retest,
    });
    if (!result.ok) error.value = `改用失败：${result.error}`;
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <div v-if="eligible" class="mt-3 border-t border-danger-edge pt-3">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
      <Button variant="secondary" size="sm" :disabled="disabled" @click="handleSwitch">改用 /v1/chat/completions 并重测</Button>
      <span class="text-[13px] text-danger-ink">上游可能不支持 /v1/responses，只支持 Chat Completions。</span>
    </div>
    <p class="mt-2 text-[12.5px] leading-[1.65] text-danger-softink">
      改用后这个模型的渠道标识会变：Grok Build 旧会话里引用旧标识的请求会改走最近一次使用的渠道（没有记录时用第一个渠道），建议在 Grok Build 里重新选一次这个模型；Codex 经中继使用时，web_search 这类内置工具会被去掉。
    </p>
    <p v-if="error" class="mt-2 text-[12.5px] font-medium text-danger-ink">{{ error }}</p>
  </div>
</template>
