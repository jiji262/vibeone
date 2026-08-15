<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";

// 多选筛选：按钮 + 勾选面板。选空 = 全部，按钮上显示已选数量。
const props = defineProps({
  label: { type: String, required: true },
  options: { type: Array, default: () => [] },
  modelValue: { type: Array, default: () => [] },
});

const emit = defineEmits(["update:modelValue"]);

const open = ref(false);
const rootRef = ref(null);

const summary = computed(() => {
  if (props.modelValue.length === 0) return "全部";
  if (props.modelValue.length === 1) return props.modelValue[0];
  return `已选 ${props.modelValue.length}`;
});

function toggle(option) {
  const next = props.modelValue.includes(option)
    ? props.modelValue.filter((item) => item !== option)
    : [...props.modelValue, option];
  emit("update:modelValue", next);
}

function handleOutside(event) {
  if (rootRef.value && !rootRef.value.contains(event.target)) {
    open.value = false;
  }
}

watch(open, (visible) => {
  if (typeof document === "undefined") return;
  if (visible) document.addEventListener("mousedown", handleOutside);
  else document.removeEventListener("mousedown", handleOutside);
});

onBeforeUnmount(() => {
  if (typeof document !== "undefined") document.removeEventListener("mousedown", handleOutside);
});
</script>

<template>
  <div ref="rootRef" class="relative">
    <button
      type="button"
      class="center-row h-[36px] gap-2 rounded px-3.5 text-[14px] transition-colors"
      :class="modelValue.length ? 'bg-accent-tint text-accent-deepink' : 'bg-chip text-ink-2 hover:text-ink'"
      :disabled="options.length === 0"
      @click="open = !open"
    >
      <span>{{ label }}</span>
      <span class="max-w-[140px] truncate font-num text-[13px]">{{ summary }}</span>
      <span class="icon-[mdi--chevron-down] text-[15px] transition-transform" :class="{ 'rotate-180': open }"></span>
    </button>

    <div
      v-if="open"
      class="absolute left-0 top-[42px] z-999 max-h-[320px] w-[280px] overflow-y-auto rounded-xl bg-card p-1.5 shadow-pop"
    >
      <button
        v-for="option in options"
        :key="option"
        type="button"
        class="flex w-full items-center gap-2.5 rounded-md px-2.5 py-2 text-left transition-colors hover:bg-chip"
        @click="toggle(option)"
      >
        <span
          class="grid size-[18px] shrink-0 place-items-center rounded-sm border-[1.5px] transition-colors"
          :class="modelValue.includes(option) ? 'border-accent bg-accent text-accent-on' : 'border-dash bg-field'"
        >
          <span v-if="modelValue.includes(option)" class="icon-[mdi--check] text-[12px]"></span>
        </span>
        <span class="min-w-0 flex-1 truncate font-num text-[13.5px]">{{ option }}</span>
      </button>
      <button
        v-if="modelValue.length"
        type="button"
        class="mt-1 w-full rounded-md px-2.5 py-2 text-left text-[13px] text-ink-3 transition-colors hover:bg-chip hover:text-ink"
        @click="emit('update:modelValue', [])"
      >
        清空
      </button>
    </div>
  </div>
</template>
