<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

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
    transform: `translateX(${activeEl.offsetLeft}px)`,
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
    class="relative inline-flex min-h-[34px] items-center border-[1.5px] border-edge-ink bg-surface"
    :class="{ 'opacity-60': disabled }"
  >
    <div
      class="pointer-events-none absolute inset-y-0 left-0 bg-ink transition-all duration-200 ease-out"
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
      class="relative z-10 center-row min-h-[31px] shrink-0 justify-center gap-1.5 px-3.5 text-sm font-semibold outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--v-acEdge)] disabled:cursor-not-allowed"
      :class="option.value === modelValue ? 'text-[color:var(--v-card)]' : 'text-ink-mute hover:text-ink'"
      @click="selectOption(option)"
    >
      <span v-if="option.icon" :class="[option.icon, 'text-[15px]']" aria-hidden="true"></span>
      <span>{{ option.label }}</span>
      <span
        v-if="option.badge !== undefined && option.badge !== null && option.badge !== ''"
        class="px-1 font-num text-[11px] leading-none"
        :class="option.value === modelValue ? 'text-[color:var(--v-card)] opacity-70' : 'text-ink-faint'"
      >
        {{ option.badge }}
      </span>
    </button>
  </div>
</template>