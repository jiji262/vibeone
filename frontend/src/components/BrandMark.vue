<script setup>
// 品牌标记：与应用图标（build/appicon.py）同一个形——中继节点 + 一进一出。
// 界面里出现在侧栏与激活页，尺寸小，所以只画轮廓，不画三条支路。
defineProps({
  size: { type: Number, default: 34 },
});
</script>

<template>
  <span
    class="grid shrink-0 place-items-center rounded-lg bg-accent"
    :style="{ width: `${size}px`, height: `${size}px` }"
  >
    <svg :width="size * 0.66" :height="size * 0.66" viewBox="0 0 512 512" fill="none" aria-hidden="true">
      <rect x="150" y="150" width="212" height="212" rx="62" stroke="currentColor" stroke-width="46" class="text-accent-on" />
      <rect x="56" y="233" width="94" height="46" rx="23" fill="currentColor" class="text-accent-on" />
      <rect x="362" y="233" width="94" height="46" rx="23" fill="currentColor" class="text-accent-on" />
    </svg>
  </span>
</template>
