<script setup>
import { computed } from "vue";

// Atrium 按钮：primary = accent 底；default/secondary = card 底 + 描边；
// ghost/text = 无底无边；danger = 危险主按钮。高度 30/34/38，radius 8。
const props = defineProps({
  variant: {
    type: String,
    default: "default",
    validator: (value) => ["default", "secondary", "primary", "danger", "ghost", "text"].includes(value),
  },
  size: {
    type: String,
    default: "md",
    validator: (value) => ["sm", "md", "lg"].includes(value),
  },
});

const sizeClass = computed(() => ({
  sm: "h-[30px] px-3 text-[13.5px]",
  md: "h-[34px] px-[14px] text-[14px]",
  lg: "h-[38px] px-[18px] text-[14.5px]",
}[props.size]));

const variantClass = computed(() => ({
  default: "bg-card text-ink border border-hairline-strong shadow-card hover:bg-well",
  secondary: "bg-card text-ink border border-hairline-strong shadow-card hover:bg-well",
  primary: "bg-accent text-accent-on shadow-card hover:brightness-[1.06]",
  danger: "bg-danger text-danger-on shadow-card hover:brightness-[1.06]",
  ghost: "bg-transparent text-ink-2 hover:bg-chip hover:text-ink",
  text: "bg-transparent text-ink-2 hover:text-ink",
}[props.variant]));
</script>

<template>
  <button
    type="button"
    class="center-row shrink-0 cursor-pointer justify-center gap-2 whitespace-nowrap rounded font-semibold outline-none transition focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-50"
    :class="[sizeClass, variantClass]"
  >
    <slot />
  </button>
</template>
