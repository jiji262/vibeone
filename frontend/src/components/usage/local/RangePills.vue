<script setup>
// 时间范围胶囊,与 vibecafe 同款六档。自定义档由父层弹出具体输入,这里只负责选中态。
const RANGES = [
  ["today", "今天"],
  ["24h", "24H"],
  ["7d", "7D"],
  ["30d", "30D"],
  ["90d", "90D"],
  ["custom", "自定义"],
];

defineProps({ modelValue: { type: String, default: "7d" } });
defineEmits(["update:modelValue"]);
</script>

<template>
  <div class="flex items-center gap-0.5 rounded-full bg-chip p-0.5">
    <button
      v-for="[key, label] in RANGES"
      :key="key"
      type="button"
      class="rounded-full px-3.5 py-1.5 font-num text-[12.5px] transition-colors"
      :class="modelValue === key ? 'bg-ink text-card' : 'text-ink-2 hover:text-ink'"
      @click="$emit('update:modelValue', key)"
    >{{ label }}</button>
  </div>
</template>
