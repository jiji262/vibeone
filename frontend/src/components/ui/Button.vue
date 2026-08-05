<script setup>
defineProps({
  variant: {
    type: String,
    default: "default",
    validator: (v) => ["default", "primary", "danger", "text"].includes(v),
  },
});
</script>

<template>
  <button
    v-if="variant === 'text'"
    type="button"
    class="!whitespace-nowrap shrink-0 cursor-pointer px-1 text-sm text-ink-mute outline-none transition-colors hover:text-ink focus-visible:ring-2 focus-visible:ring-[var(--v-acEdge)] active:text-brand disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:text-ink-mute"
  >
    <slot />
  </button>
  <button
    v-else
    type="button"
    class="!whitespace-nowrap center-row min-h-[30px] shrink-0 justify-center gap-1 px-[13px] py-[4px] text-sm font-semibold outline-none transition-all focus-visible:ring-2 focus-visible:ring-[var(--v-acEdge)] disabled:pointer-events-none disabled:opacity-50"
    :class="{
      'border-[1.5px] border-edge-ink text-ink hover:bg-ink hover:text-[color:var(--v-card)] active:translate-x-px active:translate-y-px': variant === 'default',
      'bg-brand text-brand-on shadow-print-sm hover:bg-brand-deep active:translate-x-px active:translate-y-px active:shadow-none': variant === 'primary',
      'bg-danger text-brand-on shadow-print-sm hover:opacity-90 active:translate-x-px active:translate-y-px active:shadow-none': variant === 'danger',
    }"
  >
    <slot />
  </button>
</template>
