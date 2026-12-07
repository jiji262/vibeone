<script setup>
import { autoUpdate, computePosition, flip, offset, shift } from "@floating-ui/dom";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, nextTick, onBeforeUnmount, ref, useSlots, watchPostEffect } from "vue";

const props = defineProps({
  content: { type: String, default: "" },
  copyable: { type: Boolean, default: false },
  copyText: { type: String, default: "" },
});

const slots = useSlots();
const HIDE_DELAY_MS = 300;
const COPY_RESET_DELAY_MS = 1500;
const triggerRef = ref(null);
const tooltipRef = ref(null);
const isOpen = ref(false);
const tooltipStyle = ref({ left: "0px", top: "0px", visibility: "hidden" });
const copied = ref(false);
let hideTimer = null;
let copyResetTimer = null;
let positionToken = 0;

const copyValue = computed(() => String(props.copyText || props.content || "").trim());
const hasContent = computed(() => !!props.content || !!slots.default);
const showCopyButton = computed(() => props.copyable && !!copyValue.value);

function showTooltip() {
  if (!hasContent.value) {
    return;
  }
  clearHideTimer();
  if (!isOpen.value) {
    tooltipStyle.value = { left: "0px", top: "0px", visibility: "hidden" };
  }
  isOpen.value = true;
  nextTick(() => {
    updatePosition();
  });
}

function hideTooltip() {
  positionToken += 1;
  isOpen.value = false;
}

function clearHideTimer() {
  if (hideTimer) {
    window.clearTimeout(hideTimer);
    hideTimer = null;
  }
}

function clearCopyResetTimer() {
  if (copyResetTimer) {
    window.clearTimeout(copyResetTimer);
    copyResetTimer = null;
  }
}

function scheduleHideTooltip() {
  clearHideTimer();
  hideTimer = window.setTimeout(() => {
    hideTooltip();
    hideTimer = null;
  }, HIDE_DELAY_MS);
}

function updatePosition() {
  if (!isOpen.value || !triggerRef.value || !tooltipRef.value) {
    return;
  }

  const token = ++positionToken;
  computePosition(triggerRef.value, tooltipRef.value, {
    strategy: "fixed",
    placement: "top",
    middleware: [
      offset(10),
      flip({ padding: 12 }),
      shift({ padding: 12, crossAxis: true }),
    ],
  }).then(({ x, y }) => {
    if (token !== positionToken || !isOpen.value) {
      return;
    }
    tooltipStyle.value = {
      left: `${Math.round(x)}px`,
      top: `${Math.round(y)}px`,
      visibility: "visible",
    };
  });
}

function handleCopy() {
  if (!copyValue.value) {
    return;
  }
  copyTextToClipboard(copyValue.value);
  copied.value = true;
  clearCopyResetTimer();
  copyResetTimer = window.setTimeout(() => {
    copied.value = false;
    copyResetTimer = null;
  }, COPY_RESET_DELAY_MS);
}

watchPostEffect((cleanup) => {
  if (!isOpen.value || !triggerRef.value || !tooltipRef.value) {
    return;
  }

  const stop = autoUpdate(triggerRef.value, tooltipRef.value, updatePosition);
  cleanup(() => {
    stop();
  });
});

onBeforeUnmount(() => {
  clearHideTimer();
  clearCopyResetTimer();
  hideTooltip();
});
</script>

<template>
  <span class="inline-flex">
    <button
      ref="triggerRef"
      type="button"
      class="center-row h-[20px] w-[20px] shrink-0 cursor-help justify-center rounded-full text-ink-3 transition-colors duration-150 hover:text-ink"
      @mouseenter="showTooltip"
      @mouseleave="scheduleHideTooltip"
      @focus="showTooltip"
      @blur="scheduleHideTooltip"
    >
      <span class="icon-[mdi--information-outline] text-[14px]"></span>
    </button>

    <Teleport to="body">
      <div
        v-if="isOpen"
        ref="tooltipRef"
        class="fixed z-[10000] flex max-h-[320px] max-w-[420px] flex-col overflow-hidden rounded-xl bg-inverse px-[14px] py-[11px] text-left text-[13px] leading-[1.6] text-inverse-ink shadow-pop"
        :style="tooltipStyle"
        @mouseenter="showTooltip"
        @mouseleave="scheduleHideTooltip"
      >
        <div v-if="showCopyButton" class="mb-2 flex shrink-0 justify-end">
          <button
            type="button"
            class="center-row gap-1 rounded-sm bg-inverse-ink2/25 px-2 py-1 text-[12px] text-inverse-ink transition-colors duration-150 hover:bg-inverse-ink2/40"
            @click="handleCopy"
          >
            <span :class="copied ? 'icon-[mdi--check]' : 'icon-[mdi--content-copy]'" class="text-[13px]"></span>
            <span>{{ copied ? "已复制" : "拷贝" }}</span>
          </button>
        </div>
        <div class="min-h-0 overflow-auto break-words">
          <slot>
            <div class="whitespace-pre-wrap">{{ content }}</div>
          </slot>
        </div>
      </div>
    </Teleport>
  </span>
</template>
