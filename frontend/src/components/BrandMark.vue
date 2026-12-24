<script setup>
// 品牌标记「一呼百应」：直接用应用图标本身，侧栏、Dock 和安装包里是同一张图，日夜也不变。
// 图由 build/logo/build_logo.py 生成并裁到底板，换图标时重跑脚本，不在这里改。
// 侧栏是窗口拖拽区，要关掉图片自带的拖拽，不然按住图标会拖出一张图。
import icon from "@/assets/brand/vibeone-icon.svg";

defineProps({
  size: { type: Number, default: 34 },
});
</script>

<template>
  <img :src="icon" :width="size" :height="size" alt="" class="shrink-0" draggable="false" />
</template>
