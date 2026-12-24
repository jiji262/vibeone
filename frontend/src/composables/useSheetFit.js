import { computed, onBeforeUnmount, onMounted, ref } from "vue";

// useSheetFit 在窗口放不下一页成品时把预览整体缩小。用 transform 不用 zoom:zoom 会重新排版,
// WebKit 还会把缩小后过小的字顶到最小字号,换行就和存下的不一样了。
// root 是装着各页的元素,它的外框决定有多宽;widthOf 返回一页原来多宽。
export function useSheetFit(root, widthOf) {
  const fit = ref(1);
  const height = ref(0);
  const scaled = computed(() => (fit.value < 1 ? `scale(${fit.value})` : ""));
  // transform 不改变占位,外框要自己按缩小后的高度留地方。
  const frame = computed(() => (scaled.value ? { height: `${height.value * fit.value}px` } : {}));
  const sheets = computed(() => ({ width: `${widthOf()}px`, ...(scaled.value ? { transform: scaled.value } : {}) }));

  // 量位置要在原尺寸下做。做完立刻缩回去,屏幕上看不到中间这一下。
  function atFullSize(work) {
    root.value.style.transform = "none";
    try {
      return work();
    } finally {
      root.value.style.transform = scaled.value;
    }
  }

  function note({ target, contentRect }) {
    if (target === root.value) height.value = contentRect.height;
    // 页面藏起来时宽度是 0,沿用原来的
    else if (contentRect.width > 0) fit.value = Math.min(1, contentRect.width / widthOf());
  }
  // 缩小预览会改变外框的高,等到下一帧再改,不然浏览器会报「一帧里反复调整大小」。
  const observer = typeof ResizeObserver === "undefined" ? null
    : new ResizeObserver((entries) => { requestAnimationFrame(() => entries.forEach(note)); });
  onMounted(() => {
    observer?.observe(root.value.parentElement);
    observer?.observe(root.value);
  });
  onBeforeUnmount(() => { observer?.disconnect(); });
  return { fit, frame, sheets, atFullSize };
}
