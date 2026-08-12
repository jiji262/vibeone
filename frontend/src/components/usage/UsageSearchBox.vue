<script setup>
import { onBeforeUnmount, ref, watch } from "vue";

const props = defineProps({
  modelValue: { type: String, default: "" },
  delay: { type: Number, default: 250 },
  placeholder: { type: String, default: "搜索本地证据" },
});
const emit = defineEmits(["update:modelValue", "search"]);
const text = ref(props.modelValue);
let timeoutID = null;

watch(() => props.modelValue, (value) => {
  if (value === text.value) return;
  if (timeoutID !== null) clearTimeout(timeoutID);
  timeoutID = null;
  text.value = value;
});

function queueSearch(value) {
  if (timeoutID !== null) clearTimeout(timeoutID);
  timeoutID = setTimeout(() => {
    timeoutID = null;
    emit("search", value.trim());
  }, props.delay);
}

function update(event) {
  text.value = event.target.value;
  emit("update:modelValue", text.value);
  queueSearch(text.value);
}

onBeforeUnmount(() => {
  if (timeoutID !== null) clearTimeout(timeoutID);
});
</script>

<template>
  <label class="block">
    <span class="mb-1 block font-num text-[10px] font-bold tracking-[0.08em] text-ink-faint">全文检索</span>
    <div class="flex border border-edge bg-surface-sunken focus-within:border-brand">
      <span class="flex w-8 items-center justify-center text-ink-faint">⌕</span>
      <input
        :value="text"
        type="search"
        :placeholder="placeholder"
        class="h-9 min-w-0 flex-1 bg-transparent pr-2 text-sm text-ink outline-none placeholder:text-ink-faint"
        @input="update"
      />
    </div>
  </label>
</template>
