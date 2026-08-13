<script setup>
import { computed, ref } from "vue";
import { normalizeUsageQuery, rangeBounds } from "@/state/usageQuery.js";

const ranges = ["today", "24h", "7d", "30d", "90d", "custom"];
const pricingModes = [["snapshot", "快照价"], ["current", "当前官方价"]];
const labels = { today: "今天", "24h": "24H", "7d": "7D", "30d": "30D", "90d": "90D", custom: "自定义" };
const fields = [
  ["tools", "工具", "claude-code, codex"],
  ["models", "模型", "claude-sonnet"],
  ["projects", "项目", "路径或项目名"],
  ["terminals", "终端", "terminal ID"],
  ["captureLevels", "捕获等级", "transport_full"],
];

const props = defineProps({ modelValue: { type: Object, required: true } });
const emit = defineEmits(["update:modelValue"]);
const query = computed(() => normalizeUsageQuery(props.modelValue));
const openField = ref("");

function setQuery(next) {
  emit("update:modelValue", normalizeUsageQuery({ ...query.value, ...next }));
}

function setRange(range) {
  if (range !== "custom") return setQuery({ range });
  const bounds = rangeBounds(query.value);
  return setQuery({ range, ...bounds });
}

function setPricingMode(pricingMode) {
  setQuery({ pricingMode });
}

function list(event) {
  return event.target.value.split(",").map((value) => value.trim()).filter(Boolean);
}

function setList(key, event) {
  setQuery({ [key]: list(event) });
}

function setBound(key, event) {
  setQuery({ range: "custom", [key]: event.target.value.trim() });
}

function toggleField(key) {
  openField.value = openField.value === key ? "" : key;
}

// 胶囊上直接显示当前选择，未筛选时显示「全部」，与参考站的信息密度一致。
function fieldSummary(key) {
  const values = query.value[key];
  if (!values.length) return "全部";
  return values.length === 1 ? values[0] : `${values[0]} +${values.length - 1}`;
}
</script>

<template>
  <section class="border-y border-edge-soft bg-surface-side px-4 py-3">
    <div class="flex flex-wrap items-center gap-2">
      <div class="inline-flex rounded-full bg-surface p-1 shadow-card">
        <button
          v-for="range in ranges"
          :key="range"
          type="button"
          class="rounded-full px-3 py-1 font-num text-xs font-semibold"
          :class="query.range === range ? 'bg-ink text-surface' : 'text-ink-mute hover:bg-surface-hover hover:text-ink'"
          @click="setRange(range)"
        >{{ labels[range] }}</button>
      </div>

      <div class="relative" v-for="[key, label] in fields" :key="key">
        <button
          type="button"
          class="inline-flex items-center gap-1 rounded-full border border-edge bg-surface px-3 py-1.5 text-sm text-ink-mute hover:bg-surface-hover"
          :class="query[key].length ? 'text-ink' : ''"
          @click="toggleField(key)"
        >
          <span>{{ label }}</span>
          <span class="font-num text-xs">{{ fieldSummary(key) }}</span>
          <span aria-hidden="true" class="text-ink-faint">⌄</span>
        </button>
        <div v-if="openField === key" class="absolute left-0 top-full z-10 mt-1 w-64 rounded-lg border border-edge bg-surface p-2 shadow-card">
          <input
            class="block w-full rounded border border-edge bg-surface-sunken px-2 py-1.5 font-num text-xs text-ink outline-none focus:border-brand"
            :placeholder="fields.find((item) => item[0] === key)[2]"
            :value="query[key].join(', ')"
            @change="setList(key, $event)"
          >
          <p class="mt-1 text-[11px] text-ink-faint">逗号分隔；留空表示全部</p>
        </div>
      </div>

      <div class="ml-auto flex items-center gap-2">
        <div class="inline-flex rounded-full bg-surface p-1 shadow-card">
          <button
            v-for="[mode, label] in pricingModes"
            :key="mode"
            type="button"
            class="rounded-full px-3 py-1 font-num text-xs font-semibold"
            :class="query.pricingMode === mode ? 'bg-ink text-surface' : 'text-ink-mute hover:bg-surface-hover hover:text-ink'"
            @click="setPricingMode(mode)"
          >{{ label }}</button>
        </div>
        <label class="flex items-center gap-2 text-xs text-ink-mute">
          时区
          <input class="w-[145px] rounded-full border border-edge bg-surface px-3 py-1 font-num text-xs text-ink" :value="query.timezone" @change="setQuery({ timezone: $event.target.value })">
        </label>
      </div>
    </div>

    <div v-if="query.range === 'custom'" class="mt-2 flex flex-wrap gap-2">
      <label class="text-xs text-ink-mute">开始 UTC <input class="ml-1 w-[205px] rounded-full border border-edge bg-surface px-3 py-1 font-num text-xs text-ink" placeholder="2026-08-01T00:00:00Z" :value="query.fromUTC" @change="setBound('fromUTC', $event)"></label>
      <label class="text-xs text-ink-mute">结束 UTC <input class="ml-1 w-[205px] rounded-full border border-edge bg-surface px-3 py-1 font-num text-xs text-ink" placeholder="2026-08-02T00:00:00Z" :value="query.toUTC" @change="setBound('toUTC', $event)"></label>
    </div>
  </section>
</template>
