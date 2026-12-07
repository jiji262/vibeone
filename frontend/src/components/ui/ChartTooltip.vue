<script setup>
import { autoUpdate, computePosition, flip, offset, shift } from "@floating-ui/dom";
import { computed, onBeforeUnmount, ref, watchPostEffect } from "vue";

// 图表悬停浮层统一走 Teleport + Floating UI fixed 定位：
// 1) 脱离卡片的 overflow-hidden 与局部层叠上下文，永远不会被卡片顶/侧边裁切；
// 2) 通过 flip + shift 贴近窗口边界自动翻转或平移，不飞出视口；
// 3) pointer-events-none，悬停在柱子/热力格之间滑动时不抢焦点、不闪烁。
const props = defineProps({
  open: { type: Boolean, default: false },
  anchor: { type: Object, default: null },
  placement: { type: String, default: "top" },
  fallbackPlacements: { type: Array, default: () => ["right", "left", "bottom"] },
  offsetPx: { type: Number, default: 10 },
  contentClass: { type: String, default: "" },
});

const floatingRef = ref(null);
const coords = ref({ x: 0, y: 0 });
const positioned = ref(false);
let positionToken = 0;

const visible = computed(() => Boolean(props.open && props.anchor));
const floatingStyle = computed(() => ({
  left: `${coords.value.x}px`,
  top: `${coords.value.y}px`,
  visibility: positioned.value ? "visible" : "hidden",
}));

function canMeasure(el) {
  return Boolean(el && typeof el.getBoundingClientRect === "function");
}

function updatePosition() {
  const anchor = props.anchor;
  const floating = floatingRef.value;
  if (!visible.value || typeof window === "undefined" || !canMeasure(anchor) || !canMeasure(floating)) {
    return;
  }

  const token = ++positionToken;
  computePosition(anchor, floating, {
    strategy: "fixed",
    placement: props.placement,
    middleware: [
      offset(props.offsetPx),
      flip({
        padding: 12,
        fallbackPlacements: props.fallbackPlacements,
      }),
      shift({
        padding: 12,
        crossAxis: true,
      }),
    ],
  }).then(({ x, y }) => {
    if (token !== positionToken || !visible.value) {
      return;
    }
    coords.value = {
      x: Math.round(x),
      y: Math.round(y),
    };
    positioned.value = true;
  }).catch(() => {});
}

watchPostEffect((cleanup) => {
  const anchor = props.anchor;
  const floating = floatingRef.value;
  if (!visible.value || !floating) {
    positionToken += 1;
    positioned.value = false;
    return;
  }
  if (typeof window === "undefined" || !canMeasure(anchor) || !canMeasure(floating)) {
    return;
  }

  const stop = autoUpdate(anchor, floating, updatePosition);
  cleanup(() => {
    stop();
  });
});

onBeforeUnmount(() => {
  positionToken += 1;
  positioned.value = false;
});
</script>

<template>
  <Teleport to="body">
    <div
      v-if="visible"
      ref="floatingRef"
      role="tooltip"
      class="pointer-events-none fixed z-[10000] rounded-xl bg-inverse text-inverse-ink shadow-pop"
      :class="contentClass"
      :style="floatingStyle"
    >
      <slot />
    </div>
  </Teleport>
</template>
