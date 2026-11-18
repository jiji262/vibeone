<script setup>
// 品牌标记「一道脉冲」：与应用图标同一个形，几何真源是 build/logo/build_logo.py，
// 五个矩形的坐标从生成的 vibeone-icon.svg 原样抄过来（viewBox 1024）。
// 一条信号线（canvas 色）上只有一个方波脉冲（accent 色）：Vibe = 脉冲，One = 唯一。
// 界面里尺寸小，不画超椭圆底板，用 bg-ink 方块代替。
defineProps({
  size: { type: Number, default: 34 },
});
</script>

<template>
  <span
    class="grid shrink-0 place-items-center rounded-md bg-ink shadow-soft"
    :style="{ width: `${size}px`, height: `${size}px` }"
  >
    <svg :width="size * 0.76" :height="size * 0.76" viewBox="0 0 1024 1024" aria-hidden="true">
      <rect x="168" y="564" width="200" height="56" rx="14" fill="currentColor" class="text-canvas" />
      <rect x="656" y="564" width="200" height="56" rx="14" fill="currentColor" class="text-canvas" />
      <rect x="368" y="364" width="56" height="256" rx="14" fill="currentColor" class="text-accent" />
      <rect x="368" y="364" width="288" height="56" rx="14" fill="currentColor" class="text-accent" />
      <rect x="600" y="364" width="56" height="256" rx="14" fill="currentColor" class="text-accent" />
    </svg>
  </span>
</template>
