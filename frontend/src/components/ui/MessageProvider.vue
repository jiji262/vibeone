<script setup>
import { messageState, provideMessage, removeMessage } from "@/composables/useMessage";

provideMessage();

// Atrium Toast：右下角 inverse 面，色点区分类型，从底部 +8px 淡入。
const MESSAGE_THEME = {
  success: { dotClass: "bg-accent", iconClass: "", spin: false },
  error: { dotClass: "bg-danger", iconClass: "", spin: false },
  info: { dotClass: "bg-info", iconClass: "", spin: false },
  loading: { dotClass: "", iconClass: "icon-[mingcute--loading-fill]", spin: true },
};

function resolveTheme(type) {
  return MESSAGE_THEME[type] || MESSAGE_THEME.info;
}

function handleClose(id) {
  removeMessage(id, { force: true });
}
</script>

<template>
  <div class="pointer-events-none fixed bottom-6 right-6 z-[1000] flex max-w-[calc(100vw-48px)] justify-end">
    <Transition name="atr-toast" mode="out-in">
      <div
        v-if="messageState.current"
        :key="messageState.current.id"
        class="pointer-events-auto inline-flex max-w-[420px] items-center gap-3 rounded-lg bg-inverse px-4 py-[14px] shadow-pop"
      >
        <span
          v-if="resolveTheme(messageState.current.type).dotClass"
          class="size-[7px] shrink-0 rounded-full"
          :class="resolveTheme(messageState.current.type).dotClass"
        ></span>
        <span
          v-else
          class="shrink-0 text-[15px] text-inverse-ink2"
          :class="[resolveTheme(messageState.current.type).iconClass, resolveTheme(messageState.current.type).spin ? 'atr-spin' : '']"
        ></span>
        <span class="min-w-0 text-[14.5px] font-medium leading-[1.45] text-inverse-ink">{{ messageState.current.content }}</span>
        <button
          v-if="messageState.current.type !== 'loading'"
          type="button"
          class="ml-1 shrink-0 text-[14px] text-inverse-ink2 transition-colors hover:text-inverse-ink"
          aria-label="关闭提示"
          @click="handleClose(messageState.current.id)"
        >
          <span class="icon-[ic--round-close]"></span>
        </button>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.atr-toast-enter-active,
.atr-toast-leave-active {
  transition: transform 0.2s ease-out, opacity 0.2s ease-out;
}

.atr-toast-enter-from,
.atr-toast-leave-to {
  opacity: 0;
  transform: translateY(8px);
}
</style>
