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
  neutral: "bg-chip text-ink-2",
  accent: "bg-accent-tint text-accent-deepink",
  danger: "bg-danger-tint text-danger-ink",
  warn: "bg-warn-tint text-warn-ink",
  info: "bg-info-tint text-info-ink",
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
    class="center-row shrink-0 gap-[7px] whitespace-nowrap rounded-full font-semibold"
    :class="[toneClass, size === 'sm' ? 'h-[26px] px-[11px] text-[13px]' : 'h-[28px] px-3 text-[13.5px]']"
  >
    <span
      v-if="dot"
      class="shrink-0 rounded-full"
      :class="[dotClass, size === 'sm' ? 'size-[6px]' : 'size-[7px]', pulse ? 'atr-pulse' : '']"
    ></span>
    <slot />
  </span>
</template>
