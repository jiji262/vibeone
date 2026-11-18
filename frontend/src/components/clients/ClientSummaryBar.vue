<script setup>
// 摘要条:不点开任何东西就能确认现在指向谁。未接管时显示进度，已接管时显示生效渠道 + 停用开关。
import Badge from "@/components/ui/Badge.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_DEFAULT_TIER, resolveTierTarget } from "@/state/clientBindings";
import { clientStatusText, clientStatusTone } from "@/state/clientUiSelectors";
import { takeoverPaused } from "@/state/uiClients";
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
const TONE_EDGE = {
  ok: "border-l-accent",
  warn: "border-l-warn",
  danger: "border-l-danger",
  idle: "border-l-hairline-strong",
};

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", icon: "" });
// 接管开着但服务停了:配置已按停止流程恢复,CLI 并不走本机中继。与侧栏圆点、中继页同口径报「已暂停」,
// 并盖过漂移 / 快照损坏——那两种情况由下方 TakeoverControls 单独给出处理入口。
const paused = computed(() => takeoverPaused(props.binding, appState.serviceRunning));
const tone = computed(() => (paused.value ? "idle" : clientStatusTone(props.binding, props.takeoverState)));
// 徽标与侧栏圆点同口径：漂移时这里也说漂移，不会一个说「接管中」一个亮黄灯。
const statusText = computed(() => (paused.value
  ? "已暂停（服务未运行）"
  : clientStatusText(props.binding, props.installed, props.takeoverState)));
const progressText = computed(() => `第 ${props.stepIndex} 步 / 共 3 步`);

const currentEffectiveText = computed(() => {
  const target = resolveTierTarget(appState.providers, props.binding, CLIENT_DEFAULT_TIER[props.clientId]);
  if (!target) return "已接管 · 还没解析出当前生效的模型";
  // 暂停时这份绑定并没有在生效,只说「启动后」会发往哪里。
  if (paused.value) return `服务启动后生效：${target.provider.displayName} / ${target.model.modelID}`;
  return `当前生效 · ${target.provider.displayName} / ${target.model.modelID}`;
});

const subText = computed(() => {
  if (props.binding.enabled) return currentEffectiveText.value;
  return props.installed ? "本机已检测到安装" : "本机未检测到安装";
});
</script>

<template>
  <section
    class="sticky top-0 z-10 rounded-2xl border border-hairline border-l-[3px] bg-card px-6 py-4 shadow-soft"
    :class="TONE_EDGE[tone]"
  >
    <div class="flex items-center gap-3">
      <span :class="meta.icon" class="text-[19px] text-accent-ink"></span>
      <h2 class="min-w-0 flex-1 truncate text-[15.5px] font-semibold text-ink">{{ meta.name }}</h2>
      <template v-if="binding.enabled">
        <Badge :tone="TONE_BADGE[tone]" size="sm">{{ statusText }}</Badge>
        <!-- 状态已由左侧徽标说出，开关不再重复「已接管」；label 只作 aria-label -->
        <Switch bare compact :enabled="true" :busy="saving" label="接管" @change="emit('disable')" />
      </template>
      <span v-else class="rounded-badge border border-hairline bg-well px-2.5 py-0.5 font-num text-[11.5px] text-ink-2">{{ progressText }}</span>
    </div>
    <div class="mt-1.5 font-num text-[12.5px]" :class="binding.enabled && !paused ? 'text-accent-ink' : 'text-ink-2'">{{ subText }}</div>
  </section>
</template>
