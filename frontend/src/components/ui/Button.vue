<script setup>
import { computed } from "vue";

// Atrium 按钮：primary = accent 底；default/secondary = card 底 + 描边；
// ghost/text = 无底无边；danger = 危险主按钮。高度 30/34/38，radius 8。
// 禁用态统一 ink-2 字（opacity 半透明会把字压到约 2:1，看不清也看不出不可点）；
// 有底色的变体再换成 track 实底，ghost / text 本来没底，禁用时也不凭空长出一块底。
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
  sm: "h-[31px] rounded px-3 text-[13px]",
  md: "h-[36px] rounded-md px-[15px] text-[13.5px]",
  lg: "h-[40px] rounded-md px-5 text-[14px]",
}[props.size]));

const variantClass = computed(() => ({
  default: "bg-card text-ink border border-hairline-strong shadow-soft hover:border-ink-3 hover:bg-well-2 active:scale-[0.985] disabled:border-track disabled:bg-track disabled:shadow-none",
  secondary: "bg-card text-ink border border-hairline-strong shadow-soft hover:border-ink-3 hover:bg-well-2 active:scale-[0.985] disabled:border-track disabled:bg-track disabled:shadow-none",
  primary: "bg-accent text-accent-on border border-accent shadow-soft hover:brightness-[1.06] active:scale-[0.985] disabled:border-track disabled:bg-track disabled:shadow-none",
  danger: "bg-danger text-danger-on border border-danger shadow-soft hover:brightness-[1.06] active:scale-[0.985] disabled:border-track disabled:bg-track disabled:shadow-none",
  ghost: "bg-transparent text-ink-2 border border-transparent hover:bg-chip/80 hover:text-ink active:scale-[0.985]",
  text: "bg-transparent text-ink-2 hover:text-ink",
}[props.variant]));
</script>

<template>
  <button
    type="button"
    class="center-row shrink-0 cursor-pointer justify-center gap-2 whitespace-nowrap font-semibold outline-none transition focus-visible:shadow-ring disabled:pointer-events-none disabled:text-ink-2"
    :class="[sizeClass, variantClass]"
  >
    <slot />
  </button>
</template>
