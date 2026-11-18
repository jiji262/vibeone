<script setup>
import { computed } from "vue";

// Atrium 开关：44×26（默认）/ 38×22（compact），开 = accent 底。
// bare 只渲染开关本体，标题与说明由调用方自己排版。
const props = defineProps({
  enabled: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  compact: { type: Boolean, default: false },
  bare: { type: Boolean, default: false },
  label: { type: String, default: "" },
  description: { type: String, default: "" },
  enabledText: { type: String, default: "已开启" },
  disabledText: { type: String, default: "已关闭" },
  busyText: { type: String, default: "切换中..." },
});

const emit = defineEmits(["change"]);

const trackClass = computed(() =>
  props.compact ? "h-[22px] w-[40px]" : "h-[26px] w-[46px]",
);
const knobClass = computed(() =>
  props.compact
    ? ["h-[16px] w-[16px]", props.enabled ? "translate-x-[20px]" : "translate-x-[2px]"]
    : ["h-[20px] w-[20px]", props.enabled ? "translate-x-[22px]" : "translate-x-[2px]"],
);

function handleToggle() {
  if (props.disabled || props.busy) {
    return;
  }
  emit("change", !props.enabled);
}
</script>

<template>
  <button
    v-if="bare"
    type="button"
    role="switch"
    :aria-checked="enabled"
    :aria-label="label || undefined"
    :disabled="disabled || busy"
    class="relative inline-flex shrink-0 cursor-pointer items-center rounded-full border outline-none transition-colors focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-55"
    :class="[trackClass, enabled ? 'border-accent bg-accent' : 'border-hairline-strong bg-track']"
    @click="handleToggle"
  >
    <span
      class="absolute rounded-full bg-white shadow-soft transition-transform duration-200 ease-out"
      :class="knobClass"
    ></span>
  </button>

  <div v-else class="flex items-center justify-between gap-4" :class="compact ? 'py-0' : 'py-1'">
    <div class="flex min-w-0 flex-col" :class="compact ? 'gap-[2px]' : 'gap-1'">
      <div class="font-semibold text-ink" :class="compact ? 'text-[13px]' : 'text-[14.5px]'">
        {{ label }}
      </div>
      <div v-if="description" class="text-ink-2" :class="compact ? 'text-[12px] leading-[17px]' : 'text-[13.5px] leading-[19px]'">
        {{ description }}
      </div>
      <div
        :class="[
          compact ? 'text-[12px] leading-[17px]' : 'text-[13px]',
          enabled ? 'text-accent-ink' : 'text-ink-3',
        ]"
      >
        {{ busy ? busyText : enabled ? enabledText : disabledText }}
      </div>
    </div>

    <button
      type="button"
      role="switch"
      :aria-checked="enabled"
      :aria-label="label || undefined"
      :disabled="disabled || busy"
      class="relative inline-flex shrink-0 cursor-pointer items-center rounded-full border outline-none transition-colors focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-55"
      :class="[trackClass, enabled ? 'border-accent bg-accent' : 'border-hairline-strong bg-track']"
      @click="handleToggle"
    >
      <span
        class="absolute rounded-full bg-white shadow-soft transition-transform duration-200 ease-out"
        :class="knobClass"
      ></span>
    </button>
  </div>
</template>
