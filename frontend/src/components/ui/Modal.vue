<script setup>
import Button from "@/components/ui/Button.vue";

// Atrium 确认弹窗：520 宽、radius 16，遮罩与抽屉同一档。
// 默认插槽放在正文与按钮之间，用于「不再提示」这类附加内容；不传时不渲染任何东西。
defineProps({
  visible: { type: Boolean, default: false },
  title: { type: String, default: "提示" },
  content: { type: String, default: "" },
  kicker: { type: String, default: "需要确认" },
  confirmText: { type: String, default: "确定" },
  cancelText: { type: String, default: "取消" },
  showCancel: { type: Boolean, default: true },
  danger: { type: Boolean, default: false },
  confirmDisabled: { type: Boolean, default: false },
  // 非空时在取消与确定之间多一个按钮(三选一),点它发 extra。
  extraText: { type: String, default: "" },
});

const emit = defineEmits(["update:visible", "confirm", "cancel", "extra"]);

function handleConfirm() {
  emit("confirm");
  emit("update:visible", false);
}

function handleCancel() {
  emit("cancel");
  emit("update:visible", false);
}

function handleExtra() {
  emit("extra");
  emit("update:visible", false);
}
</script>

<template>
  <Teleport to="body">
    <Transition name="atr-fade">
      <div
        v-show="visible"
        class="fixed inset-0 z-999 flex items-center justify-center p-4"
        style="background: var(--atr-scrim)"
        @click.self="handleCancel"
      >
        <Transition name="atr-pop">
          <div
            v-show="visible"
            class="relative z-10 w-full max-w-[520px] overflow-hidden rounded-3xl bg-card p-[26px] shadow-modal"
            @click.stop
          >
            <span
              v-if="kicker"
              class="center-row h-[26px] w-fit gap-2 rounded-full px-[11px] text-[13px] font-semibold"
              :class="danger ? 'bg-danger-tint text-danger-ink' : 'bg-warn-tint text-warn-ink'"
            >{{ kicker }}</span>
            <h3 class="mt-[14px] text-[20px] font-semibold tracking-[-0.015em] text-ink">{{ title }}</h3>
            <p class="mt-[10px] max-h-[55vh] overflow-y-auto whitespace-pre-wrap break-words text-[15px] leading-[1.7] text-ink-2">
              {{ content }}
            </p>
            <slot />
            <!-- 三个按钮在英日俄文案下放不下一行,允许折行;两按钮的确认框不变 -->
            <div class="mt-6 flex justify-end gap-[10px]" :class="extraText ? 'flex-wrap' : ''">
              <Button v-if="showCancel" variant="ghost" size="lg" @click="handleCancel">{{ cancelText }}</Button>
              <Button v-if="extraText" variant="secondary" size="lg" @click="handleExtra">{{ extraText }}</Button>
              <Button :variant="danger ? 'danger' : 'primary'" size="lg" :disabled="confirmDisabled" @click="handleConfirm">
                {{ confirmText }}
              </Button>
            </div>
          </div>
        </Transition>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.atr-fade-enter-active,
.atr-fade-leave-active {
  transition: opacity 0.22s ease;
}
.atr-fade-enter-from,
.atr-fade-leave-to {
  opacity: 0;
}

.atr-pop-enter-active,
.atr-pop-leave-active {
  transition: opacity 0.18s ease-out, transform 0.18s ease-out;
}
.atr-pop-enter-from,
.atr-pop-leave-to {
  opacity: 0;
  transform: scale(0.97) translateY(6px);
}
</style>
