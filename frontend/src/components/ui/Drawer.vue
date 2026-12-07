<script setup>
import { onBeforeUnmount, watch } from "vue";

// Atrium 抽屉：右侧 520px 固定，card 面，头部 / 滚动体 / 底部操作条三段式。
// 编辑动作全在抽屉里发生，背后的列表始终可见。
const props = defineProps({
  visible: { type: Boolean, default: false },
  kicker: { type: String, default: "" },
  title: { type: String, default: "" },
  width: { type: Number, default: 520 },
});

const emit = defineEmits(["close"]);

function handleKeydown(event) {
  if (event.key === "Escape" && !event.defaultPrevented) {
    emit("close");
  }
}

watch(
  () => props.visible,
  (visible) => {
    if (typeof window === "undefined") return;
    if (visible) {
      window.addEventListener("keydown", handleKeydown);
    } else {
      window.removeEventListener("keydown", handleKeydown);
    }
  },
  { immediate: true },
);

onBeforeUnmount(() => {
  if (typeof window !== "undefined") {
    window.removeEventListener("keydown", handleKeydown);
  }
});
</script>

<template>
  <Teleport to="body">
    <Transition name="atr-fade">
      <div
        v-if="visible"
        class="fixed inset-0 z-999"
        style="background: var(--atr-scrim)"
        @click.self="emit('close')"
      ></div>
    </Transition>
    <Transition name="atr-drawer">
      <aside
        v-if="visible"
        class="fixed inset-y-0 right-0 z-9999 flex flex-col bg-card shadow-drawer"
        :style="{ width: `${width}px` }"
        role="dialog"
        aria-modal="true"
      >
        <header class="shrink-0 border-b border-hairline px-7 pb-5 pt-[26px]">
          <div class="flex items-center gap-3">
            <span class="font-num text-[11.5px] font-medium uppercase tracking-[0.14em] text-ink-3">{{ kicker }}</span>
            <button
              type="button"
              class="ml-auto grid size-[30px] place-items-center rounded bg-chip text-ink-2 transition-colors hover:text-ink"
              aria-label="关闭"
              @click="emit('close')"
            >
              <span class="icon-[ic--round-close] text-[15px]"></span>
            </button>
          </div>
          <h2 class="mt-3 truncate text-[23px] font-semibold tracking-[-0.02em] text-ink">{{ title }}</h2>
          <div v-if="$slots.status" class="mt-2 flex items-center gap-[10px]">
            <slot name="status" />
          </div>
        </header>

        <div class="min-h-0 flex-1 overflow-y-auto px-7 py-[22px]">
          <slot />
        </div>

        <footer v-if="$slots.footer" class="flex shrink-0 items-center gap-3 border-t border-hairline bg-foot px-7 py-[18px]">
          <slot name="footer" />
        </footer>
      </aside>
    </Transition>
  </Teleport>
</template>
