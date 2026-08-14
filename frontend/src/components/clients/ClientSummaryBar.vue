<script setup>
// 摘要条:不点开任何东西就能确认现在指向谁。未接管时显示进度，已接管时显示生效渠道 + 停用开关。
import Badge from "@/components/ui/Badge.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_DEFAULT_TIER, resolveTierTarget } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone } from "@/state/clientUiSelectors";
import { computed } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  binding: { type: Object, required: true },
  installed: { type: Boolean, default: false },
  saving: { type: Boolean, default: false },
  stepIndex: { type: Number, default: 1 },
  takeoverState: { type: Object, default: null },
});
const emit = defineEmits(["disable"]);

const TONE_BADGE = { ok: "accent", warn: "warn", danger: "danger", idle: "neutral" };

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", icon: "" });
const tone = computed(() => clientStatusTone(props.binding, props.takeoverState));
// 徽标与侧栏圆点同口径：漂移时这里也说漂移，不会一个说「接管中」一个亮黄灯。
const statusText = computed(() => clientStatusText(props.binding, props.installed, props.takeoverState));
const progressText = computed(() => `第 ${props.stepIndex} 步 / 共 3 步`);

const currentEffectiveText = computed(() => {
  const target = resolveTierTarget(appState.providers, props.binding, CLIENT_DEFAULT_TIER[props.clientId]);
  if (!target) return "已接管 · 还没解析出当前生效的模型";
  return `当前生效 · ${target.provider.displayName} / ${target.model.modelID}`;
});

const subText = computed(() => {
  if (props.binding.enabled) return currentEffectiveText.value;
  return props.installed ? "本机已检测到安装" : "本机未检测到安装";
});
</script>

<template>
  <section class="sticky top-0 z-10 rounded-2xl bg-card px-6 py-4 shadow-card">
    <div class="flex items-center gap-3">
      <span :class="meta.icon" class="text-[18px]"></span>
      <h2 class="min-w-0 flex-1 truncate text-[16px] font-semibold">{{ meta.name }}</h2>
      <template v-if="binding.enabled">
        <Badge :tone="TONE_BADGE[tone]" size="sm">{{ statusText }}</Badge>
        <Switch compact :enabled="true" :busy="saving" label="接管" enabled-text="已接管" @change="emit('disable')" />
      </template>
      <span v-else class="font-num text-[12.5px] text-ink-3">{{ progressText }}</span>
    </div>
    <div class="mt-1.5 text-[13px]" :class="binding.enabled ? 'text-accent-ink' : 'text-ink-2'">{{ subText }}</div>
  </section>
</template>
