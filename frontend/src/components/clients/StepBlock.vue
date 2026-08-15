<script setup>
// 一级台阶。同一套 UI 承担引导与常态两种密度:展开是编辑面,折叠是一行结论摘要。
// 未解锁的台阶不可展开,右侧写清在等哪一步。
const props = defineProps({
  index: { type: Number, required: true },
  title: { type: String, required: true },
  done: { type: Boolean, default: false },
  locked: { type: Boolean, default: false },
  lockedHint: { type: String, default: "" },
  summary: { type: String, default: "" },
  expanded: { type: Boolean, default: false },
});
const emit = defineEmits(["toggle"]);

function handleClick() {
  if (props.locked) return;
  emit("toggle");
}
</script>

<template>
  <section class="overflow-hidden rounded-2xl bg-card shadow-card" :class="{ 'opacity-55': locked }">
    <button
      type="button"
      class="flex w-full items-center gap-3 px-6 py-4 text-left transition-colors"
      :class="locked ? 'cursor-default' : 'hover:bg-well/60'"
      :disabled="locked"
      @click="handleClick"
    >
      <span
        class="grid size-[24px] shrink-0 place-items-center rounded-full font-num text-[12px] font-semibold"
        :class="done ? 'bg-accent text-accent-on' : (locked ? 'bg-chip text-ink-3' : 'border border-accent text-accent-ink')"
      >{{ done ? "✓" : index }}</span>
      <span class="min-w-0 flex-1">
        <span class="block text-[15px] font-semibold">{{ title }}</span>
        <span v-if="summary && !expanded" class="mt-0.5 block truncate font-num text-[12.5px] text-ink-3">{{ summary }}</span>
      </span>
      <span v-if="locked" class="shrink-0 text-[12.5px] text-ink-3">{{ lockedHint }}</span>
      <span v-else class="icon-[mdi--chevron-down] shrink-0 text-[18px] text-ink-3 transition-transform" :class="{ 'rotate-180': expanded }"></span>
    </button>
    <div v-if="expanded && !locked" class="border-t border-hairline px-6 pb-5 pt-4">
      <slot />
    </div>
  </section>
</template>
