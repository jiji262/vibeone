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
  <section
    class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft transition-all"
    :class="[
      locked ? 'opacity-60' : '',
      expanded && !locked ? 'border-l-[3px] border-l-accent' : '',
    ]"
  >
    <button
      type="button"
      class="flex w-full items-center gap-3.5 px-6 py-4 text-left transition-colors"
      :class="[
        locked ? 'cursor-default' : 'hover:bg-well/55',
        expanded && !locked ? 'bg-well/40' : '',
      ]"
      :disabled="locked"
      @click="handleClick"
    >
      <span
        class="grid h-[26px] min-w-[30px] shrink-0 place-items-center rounded-md border px-1.5 font-num text-[11.5px] font-semibold tracking-[0.04em]"
        :class="done
          ? 'border-accent bg-accent text-accent-on'
          : (locked ? 'border-hairline bg-chip text-ink-3' : 'border-accent/40 bg-accent-tint text-accent-ink')"
      >{{ done ? "✓" : String(index).padStart(2, "0") }}</span>
      <span class="min-w-0 flex-1">
        <span class="block text-[15px] font-semibold text-ink">{{ title }}</span>
        <span v-if="summary && !expanded" class="mt-0.5 block truncate font-num text-[12.5px] text-ink-2">{{ summary }}</span>
      </span>
      <span v-if="locked" class="shrink-0 rounded-badge border border-hairline bg-well px-2.5 py-0.5 text-[11.5px] text-ink-3">{{ lockedHint }}</span>
      <span v-else class="icon-[mdi--chevron-down] shrink-0 text-[18px] text-ink-3 transition-transform" :class="{ 'rotate-180': expanded }"></span>
    </button>
    <div v-if="expanded && !locked" class="border-t border-hairline px-6 pb-6 pt-5">
      <slot />
    </div>
  </section>
</template>
