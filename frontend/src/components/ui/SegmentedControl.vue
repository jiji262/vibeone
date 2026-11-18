<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

// Atrium 分段控件：chip 底 radius 10 padding 3，选中片 card 底 + 卡片投影。
const props = defineProps({
  modelValue: { type: String, default: "" },
  options: {
    type: Array,
    default: () => [],
    // 每项：{ label, value, icon?, badge? }
  },
  disabled: { type: Boolean, default: false },
  ariaLabel: { type: String, default: "" },
});

const emit = defineEmits(["update:modelValue"]);

const trackRef = ref(null);
const optionRefs = ref([]);
const indicatorStyle = ref({ opacity: 0 });

function setOptionRef(el, index) {
  if (el) {
    optionRefs.value[index] = el;
  }
}

function updateIndicator() {
  const index = props.options.findIndex((option) => option.value === props.modelValue);
  const activeEl = optionRefs.value[index];
  if (!activeEl || !trackRef.value) {
    indicatorStyle.value = { opacity: 0 };
    return;
  }

  indicatorStyle.value = {
    opacity: 1,
    width: `${activeEl.offsetWidth}px`,
    transform: `translateX(${activeEl.offsetLeft - 3}px)`,
  };
}

function selectOption(option) {
  if (props.disabled || option.value === props.modelValue) {
    return;
  }
  emit("update:modelValue", option.value);
}

let resizeObserver = null;

onMounted(() => {
  nextTick(updateIndicator);
  if (typeof ResizeObserver !== "undefined" && trackRef.value) {
    resizeObserver = new ResizeObserver(() => updateIndicator());
    resizeObserver.observe(trackRef.value);
  }
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
});

watch(
  () => [props.modelValue, props.options],
  () => nextTick(updateIndicator),
  { deep: true },
);
</script>

<template>
  <div
    ref="trackRef"
    role="tablist"
    :aria-label="ariaLabel || undefined"
    class="relative inline-flex items-center gap-[2px] rounded-lg border border-hairline bg-well p-[3px]"
    :class="{ 'opacity-60': disabled }"
  >
    <div
      class="pointer-events-none absolute inset-y-[3px] left-[3px] rounded border border-hairline/80 bg-card shadow-soft transition-all duration-200 ease-out"
      :style="indicatorStyle"
    ></div>

    <button
      v-for="(option, index) in options"
      :key="option.value"
      :ref="(el) => setOptionRef(el, index)"
      type="button"
      role="tab"
      :aria-selected="option.value === modelValue"
      :disabled="disabled"
      class="relative z-10 center-row h-[30px] shrink-0 cursor-pointer justify-center gap-2 whitespace-nowrap rounded px-3.5 text-[13.5px] outline-none transition-colors focus-visible:shadow-ring disabled:cursor-not-allowed"
      :class="option.value === modelValue ? 'font-semibold text-ink' : 'font-medium text-ink-2 hover:text-ink'"
      @click="selectOption(option)"
    >
      <span v-if="option.icon" :class="[option.icon, 'text-[14.5px]']" aria-hidden="true"></span>
      <span>{{ option.label }}</span>
      <span
        v-if="option.badge !== undefined && option.badge !== null && option.badge !== ''"
        class="rounded-badge border px-1.5 py-[1px] font-num text-[11px] font-medium leading-none"
        :class="option.value === modelValue ? 'border-accent/30 bg-accent-tint text-accent-ink' : 'border-hairline bg-chip text-ink-2'"
      >
        {{ option.badge }}
      </span>
    </button>
  </div>
</template>
