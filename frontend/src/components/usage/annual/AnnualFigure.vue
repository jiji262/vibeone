<script setup>
import { computed, onMounted, ref, watch } from "vue";
import { copySheet, posterFonts } from "@/composables/usePosterSheets";
import { posterContent, posterLabel } from "@/state/annualPoster.js";
import { drawPoster, heroHeight, POSTER_SIZE } from "@/utils/annualPoster/poster.js";

// 报告开头的图案,就是分享图。footer 为 false 时只有图案和数字:长图的说明和仓库链接写在正文里。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true },
  footer: { type: Boolean, default: true },
  // 相对分享图原尺寸的放大倍数,要等于成品的像素宽 ÷ 1080,存下的图才不糊
  scale: { type: Number, required: true },
  // 页面上显示多宽
  width: { type: Number, required: true },
});

const canvas = ref(null);
const poster = computed(() => posterContent(props.review, props.view));
const ratio = computed(() => `${POSTER_SIZE.width} / ${props.footer ? POSTER_SIZE.height : heroHeight(props.view.figure)}`);

// 页面上显示的是平滑缩小过的一份,成品要画的原尺寸那张挂在 original 上,见 annualPaint.js。
function show() {
  if (canvas.value?.original) copySheet(canvas.value, canvas.value.original, props.width);
}
async function draw() {
  await posterFonts();
  if (!canvas.value) return;
  canvas.value.original ??= document.createElement("canvas");
  drawPoster(canvas.value.original, poster.value, { scale: props.scale, footer: props.footer });
  show();
}
onMounted(draw);
watch(poster, draw);
watch(() => props.width, show);
</script>

<template>
  <canvas ref="canvas" class="ar-figure" role="img" :aria-label="posterLabel(review, view)" :style="{ aspectRatio: ratio }"></canvas>
</template>
