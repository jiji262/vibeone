<script setup>
import { computed, ref, useAttrs, watch } from "vue";

defineOptions({
  inheritAttrs: false,
});

// Atrium 输入框：凹陷式（field 底、无边框），聚焦换 card 底 + accent 边 + 焦环。
const props = defineProps({
  modelValue: { type: String, default: "" },
  type: { type: String, default: "text" },
  placeholder: { type: String, default: "" },
  disabled: { type: Boolean, default: false },
  invalid: { type: Boolean, default: false },
  mono: { type: Boolean, default: false },
  size: { type: String, default: "md", validator: (value) => ["sm", "md", "lg"].includes(value) },
  allowVisibilityToggle: { type: Boolean, default: false },
  // 未聚焦、未报错时的描边色。直接传 class 会输给这里的 border-transparent（tailwind 产物里它排在后面），
  // 所以单开一个口子；聚焦与报错仍由下方 tone 接管。
  borderClass: { type: String, default: "border-hairline" },
});

const emit = defineEmits(["update:modelValue"]);
const attrs = useAttrs();
const isPasswordVisible = ref(false);

const canToggleVisibility = computed(() => props.type === "password" && props.allowVisibilityToggle);
const inputType = computed(() => {
  if (!canToggleVisibility.value) {
    return props.type;
  }
  return isPasswordVisible.value ? "text" : "password";
});

const sizeClass = computed(() => ({
  sm: "h-[34px] rounded px-3 text-[13.5px]",
  md: "h-[38px] rounded-md px-[14px] text-[14px]",
  lg: "h-[50px] rounded-lg px-4 text-[16.5px] tracking-[0.05em]",
}[props.size]));

const toneClass = computed(() =>
  props.invalid
    ? "bg-card border border-danger shadow-ring-danger"
    : `border ${props.borderClass} bg-field hover:border-hairline-strong focus:border-accent focus:bg-card focus:shadow-ring`,
);

watch(
  () => [props.type, props.allowVisibilityToggle],
  ([type, allowVisibilityToggle]) => {
    if (type !== "password" || !allowVisibilityToggle) {
      isPasswordVisible.value = false;
    }
  },
  { immediate: true },
);

function handleInput(event) {
  emit("update:modelValue", event?.target?.value ?? "");
}

function toggleVisibility() {
  if (!canToggleVisibility.value || props.disabled) {
    return;
  }
  isPasswordVisible.value = !isPasswordVisible.value;
}
</script>

<template>
  <div class="relative w-full">
    <input
      v-bind="attrs"
      :value="modelValue"
      :type="inputType"
      :placeholder="placeholder"
      :disabled="disabled"
      class="w-full text-ink outline-none transition placeholder:text-ink-3 disabled:cursor-not-allowed disabled:opacity-60"
      :class="[sizeClass, toneClass, mono ? 'font-num' : '', canToggleVisibility ? 'pr-11' : '']"
      @input="handleInput"
    />

    <button
      v-if="canToggleVisibility"
      type="button"
      class="absolute inset-y-0 right-0 center-row px-3 text-ink-3 transition-colors hover:text-ink focus:text-ink focus:outline-none disabled:cursor-not-allowed disabled:opacity-50"
      :aria-label="isPasswordVisible ? '隐藏访问密钥' : '显示访问密钥'"
      :aria-pressed="isPasswordVisible"
      :disabled="disabled"
      @click="toggleVisibility"
    >
      <span
        :class="[
          isPasswordVisible ? 'icon-[mdi--eye-off-outline]' : 'icon-[mdi--eye-outline]',
          'text-[17px]',
        ]"
      ></span>
    </button>
  </div>
</template>
