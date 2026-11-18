<script setup>
import { computed } from "vue";

// Atrium 胶囊徽标：tint 底 + 同色系文字 + 7px 状态点，高 26–28。
const props = defineProps({
  tone: {
    type: String,
    default: "neutral",
    validator: (value) => ["neutral", "accent", "danger", "warn", "info"].includes(value),
  },
  dot: { type: Boolean, default: true },
  pulse: { type: Boolean, default: false },
  size: { type: String, default: "md", validator: (value) => ["sm", "md"].includes(value) },
});

const toneClass = computed(() => ({
  neutral: "border-hairline bg-well text-ink-2",
  accent: "border-accent/30 bg-accent-tint text-accent-ink",
  danger: "border-danger-edge bg-danger-tint text-danger-ink",
  warn: "border-warn/30 bg-warn-tint text-warn-ink",
  info: "border-info/30 bg-info-tint text-info-ink",
}[props.tone]));

const dotClass = computed(() => ({
  neutral: "bg-dot",
  accent: "bg-accent",
  danger: "bg-danger",
  warn: "bg-warn",
  info: "bg-info",
}[props.tone]));
</script>

<template>
  <span
    class="center-row shrink-0 gap-[7px] whitespace-nowrap rounded-badge border font-semibold"
    :class="[toneClass, size === 'sm' ? 'h-[24px] px-[10px] text-[12px]' : 'h-[28px] px-3 text-[12.5px]']"
  >
    <span
      v-if="dot"
      class="shrink-0 rounded-full"
      :class="[dotClass, size === 'sm' ? 'size-[6px]' : 'size-[7px]', pulse ? 'atr-pulse' : '']"
    ></span>
    <slot />
  </span>
</template>
