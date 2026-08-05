<script setup>
const props = defineProps({
  enabled: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  compact: { type: Boolean, default: false },
  label: { type: String, default: "" },
  description: { type: String, default: "" },
  enabledText: { type: String, default: "已开启" },
  disabledText: { type: String, default: "已关闭" },
  busyText: { type: String, default: "切换中..." },
});

const emit = defineEmits(["change"]);

function handleToggle() {
  if (props.disabled || props.busy) {
    return;
  }
  emit("change", !props.enabled);
}
</script>

<template>
  <div
    class="flex items-center justify-between gap-4"
    :class="compact ? 'py-0' : 'py-1'"
  >
    <div class="flex min-w-0 flex-col" :class="compact ? 'gap-[2px]' : 'gap-1'">
      <div :class="compact ? 'text-[12px]' : 'text-sm'" class="font-medium text-white">
        {{ label }}
      </div>
      <div
        v-if="description"
        :class="compact ? 'text-[11px] leading-[16px]' : 'text-xs'"
        class="text-ink-mute"
      >
        {{ description }}
      </div>
      <div
        :class="[
          compact ? 'text-[11px] leading-[16px]' : 'text-xs',
          enabled ? 'text-brand' : 'text-ink-mute',
        ]"
      >
        {{ busy ? busyText : enabled ? enabledText : disabledText }}
      </div>
    </div>

    <button
      type="button"
      role="switch"
      :aria-checked="enabled"
      :disabled="disabled || busy"
      class="relative inline-flex h-[24px] w-[42px] shrink-0 cursor-pointer border-[1.5px] outline-none transition-all duration-200 ease-out disabled:cursor-not-allowed disabled:opacity-55 focus-visible:ring-2 focus-visible:ring-[var(--v-acEdge)]"
      :class="enabled ? 'border-brand bg-brand-tint' : 'border-edge-strong bg-surface-hover'"
      @click="handleToggle"
    >
      <span
        class="absolute left-[2px] top-[2px] inline-flex h-[16px] w-[16px] border-[1.5px] border-edge-ink bg-surface transition-all duration-200 ease-out"
        :class="enabled ? 'translate-x-[18px] !border-brand !bg-brand' : 'translate-x-0'"
      />
    </button>
  </div>
</template>