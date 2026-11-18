<script setup>
import { ref, watch } from "vue";
import { customBoundsFromDates, datesFromCustomBounds } from "@/state/usageQuery.js";

// 时间范围胶囊,与 vibecafe 同款六档。自定义档点击弹出起止日期面板,
// 「应用」后才生效;其余档位即点即换并收起面板。
const RANGES = [
  ["today", "今天"],
  ["24h", "24H"],
  ["7d", "7D"],
  ["30d", "30D"],
  ["90d", "90D"],
  ["custom", "自定义"],
];

const props = defineProps({
  modelValue: { type: String, default: "7d" },
  fromUTC: { type: String, default: "" },
  toUTC: { type: String, default: "" },
});
const emit = defineEmits(["update:modelValue", "apply-custom"]);

const pickerOpen = ref(false);
const fromDate = ref("");
const toDate = ref("");

// 打开面板时回填当前自定义界(若有),否则默认最近 7 天。
function openPicker() {
  const existing = props.modelValue === "custom" ? datesFromCustomBounds(props.fromUTC, props.toUTC) : null;
  if (existing) {
    fromDate.value = existing.fromDate;
    toDate.value = existing.toDate;
  } else if (!fromDate.value || !toDate.value) {
    const now = new Date();
    const key = (date) =>
      `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
    toDate.value = key(now);
    now.setDate(now.getDate() - 6);
    fromDate.value = key(now);
  }
  pickerOpen.value = true;
}

function select(key) {
  if (key === "custom") {
    pickerOpen.value ? (pickerOpen.value = false) : openPicker();
    return;
  }
  pickerOpen.value = false;
  emit("update:modelValue", key);
}

function apply() {
  const bounds = customBoundsFromDates(fromDate.value, toDate.value);
  if (!bounds) return;
  pickerOpen.value = false;
  emit("apply-custom", bounds);
}

watch(() => props.modelValue, (value) => {
  if (value !== "custom") pickerOpen.value = false;
});
</script>

<template>
  <div class="relative">
    <div class="inline-flex items-center gap-[3px] rounded-lg border border-hairline bg-well p-1">
      <button
        v-for="[key, label] in RANGES"
        :key="key"
        type="button"
        class="h-[28px] rounded-md border px-3 font-num text-[12.5px] transition-all focus-visible:shadow-ring"
        :class="modelValue === key
          ? 'border-hairline bg-card font-semibold text-ink shadow-soft'
          : 'border-transparent font-medium text-ink-2 hover:text-ink'"
        @click="select(key)"
      >{{ label }}</button>
    </div>
    <div
      v-if="pickerOpen"
      class="absolute left-0 top-full z-30 mt-2 flex w-max flex-nowrap items-end gap-3 rounded-xl border border-hairline-strong bg-card p-4 shadow-pop"
    >
      <label class="flex flex-col gap-1.5">
        <span class="text-[12px] font-medium text-ink-2">开始日期</span>
        <input
          v-model="fromDate"
          type="date"
          :max="toDate || undefined"
          class="h-8 rounded-md border border-hairline bg-field px-2.5 font-num text-[12.5px] text-ink outline-none focus:border-accent focus:bg-card"
        />
      </label>
      <span class="pb-1.5 text-[12.5px] text-ink-3">–</span>
      <label class="flex flex-col gap-1.5">
        <span class="text-[12px] font-medium text-ink-2">结束日期</span>
        <input
          v-model="toDate"
          type="date"
          :min="fromDate || undefined"
          class="h-8 rounded-md border border-hairline bg-field px-2.5 font-num text-[12.5px] text-ink outline-none focus:border-accent focus:bg-card"
        />
      </label>
      <button
        type="button"
        class="center-row h-8 shrink-0 whitespace-nowrap rounded-md border border-accent bg-accent px-4 text-[12.5px] font-medium text-accent-on transition-opacity focus-visible:shadow-ring disabled:opacity-50"
        :disabled="!customBoundsFromDates(fromDate, toDate)"
        @click="apply"
      >应用</button>
    </div>
  </div>
</template>
