<script setup>
import { computed } from "vue";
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
</script>

<template>
  <section class="border-y border-edge-strong bg-surface-side px-4 py-3">
    <div class="flex flex-wrap items-center gap-2">
      <span class="font-num text-[10px] font-bold tracking-[0.14em] text-ink-faint">TIME WINDOW</span>
      <div class="flex border border-edge-strong">
        <button
          v-for="range in ranges"
          :key="range"
          type="button"
          class="border-r border-edge px-2 py-1 text-xs font-semibold last:border-r-0"
          :class="query.range === range ? 'bg-brand text-brand-on' : 'text-ink-mute hover:bg-surface-hover hover:text-ink'"
          @click="setRange(range)"
        >{{ labels[range] }}</button>
      </div>
      <div class="flex items-center gap-2 text-xs text-ink-mute">
        <span>价格</span>
        <div class="flex border border-edge">
          <button v-for="[mode, label] in pricingModes" :key="mode" type="button" class="px-2 py-1 text-xs font-semibold" :class="query.pricingMode === mode ? 'bg-brand text-brand-on' : 'text-ink-mute hover:bg-surface-hover hover:text-ink'" @click="setPricingMode(mode)">{{ label }}</button>
        </div>
      </div>
      <label class="ml-auto flex items-center gap-2 text-xs text-ink-mute">
        时区
        <input class="w-[145px] border border-edge bg-surface px-2 py-1 font-num text-xs text-ink" :value="query.timezone" @change="setQuery({ timezone: $event.target.value })">
      </label>
    </div>

    <div v-if="query.range === 'custom'" class="mt-2 flex flex-wrap gap-2">
      <label class="text-xs text-ink-mute">开始 UTC <input class="ml-1 w-[205px] border border-edge bg-surface px-2 py-1 font-num text-xs text-ink" placeholder="2026-08-01T00:00:00Z" :value="query.fromUTC" @change="setBound('fromUTC', $event)"></label>
      <label class="text-xs text-ink-mute">结束 UTC <input class="ml-1 w-[205px] border border-edge bg-surface px-2 py-1 font-num text-xs text-ink" placeholder="2026-08-02T00:00:00Z" :value="query.toUTC" @change="setBound('toUTC', $event)"></label>
    </div>

    <div class="mt-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-5">
      <label v-for="[key, label, placeholder] in fields" :key="key" class="min-w-0 text-[11px] text-ink-faint">
        {{ label }}
        <input class="mt-1 block w-full border border-edge bg-surface px-2 py-1.5 font-num text-xs text-ink outline-none focus:border-brand" :placeholder="placeholder" :value="query[key].join(', ')" @change="setList(key, $event)">
      </label>
    </div>
  </section>
</template>
