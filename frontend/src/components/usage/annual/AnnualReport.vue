<script setup>
import { computed, nextTick, ref } from "vue";
import AnnualFigure from "@/components/usage/annual/AnnualFigure.vue";
import AnnualFoot from "@/components/usage/annual/AnnualFoot.vue";
import AnnualSection from "@/components/usage/annual/AnnualSection.vue";
import { posterFonts } from "@/composables/usePosterSheets";
import { useReportPages } from "@/composables/useReportPages";
import { useSheetFit } from "@/composables/useSheetFit";
import { reportSections, SHEETS } from "@/state/annualSections.js";
import { annualStory } from "@/state/annualStory.js";
import { paintSheet, repoLinks } from "@/utils/annualPaint.js";
import { POSTER_SIZE, REPO_AREA } from "@/utils/annualPoster/poster.js";

// 年度报告的成品:图片是一张长图,PDF 是封面加几页 A4。页面上看到的就是存下的,paint 照着它画。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true }, // { locale, theme, figure, showCost, format }
});

const root = ref(null);
const sheet = computed(() => SHEETS[props.view.format]);
const paged = computed(() => props.view.format === "pdf");
const figureScale = computed(() => (sheet.value.width * sheet.value.scale) / POSTER_SIZE.width);
const story = computed(() => annualStory(props.review, props.view));
const sections = computed(() => reportSections(props.review));
const { fit, frame, sheets, atFullSize } = useSheetFit(root, () => sheet.value.width);
const pages = useReportPages(root, () => ({ sections: sections.value, paged: paged.value }), {
  atFullSize, watched: () => [props.review, props.view],
});
const coverLink = Object.fromEntries(Object.entries(REPO_AREA).map(([side, share]) => [side, `${share * 100}%`]));

function encode(node) {
  const canvas = paintSheet(node, sheet.value.scale);
  const image = canvas.toDataURL("image/png").split(",")[1];
  canvas.width = 0; // 立刻放掉这张大图占的内存,不等垃圾回收
  return image;
}

// 先让「保存中…」显示出来再画:画的时候页面不响应。窗口被挡住时浏览器不派发动画帧,等一会儿就不等了。
const FRAME_WAIT_MS = 200;
const nextFrame = () => new Promise((resolve) => {
  requestAnimationFrame(() => setTimeout(resolve));
  setTimeout(resolve, FRAME_WAIT_MS);
});

async function paint() {
  await posterFonts();
  await nextTick();
  await nextFrame();
  return atFullSize(() => {
    const nodes = [...root.value.children];
    return {
      images: nodes.map(encode),
      links: paged.value ? nodes.flatMap((node, page) => repoLinks(node).map((area) => ({ page, ...area }))) : [],
    };
  });
}
defineExpose({ paint });
</script>

<template>
  <div :style="frame">
    <div ref="root" class="ar-sheets" :style="sheets">
      <article v-if="paged" class="ar ar-pdf ar-cover" :data-theme="view.theme">
        <div class="ar-cover-art">
          <AnnualFigure :review="review" :view="view" :scale="figureScale" :width="sheet.width * fit" />
          <span class="ar-cover-link" data-repo :style="coverLink"></span>
        </div>
      </article>
      <article v-for="(page, index) in pages" :key="index" class="ar" :class="`ar-${view.format}`" :data-theme="view.theme">
        <AnnualFigure v-if="!paged" :review="review" :view="view" :footer="false" :scale="figureScale" :width="sheet.width * fit" />
        <div class="ar-body" :style="paged ? { gap: `${page.gap}px` } : null">
          <AnnualSection v-for="id in page.items" :id="id" :key="id" :text="story[id]" :review="review" :view="view" />
        </div>
        <AnnualFoot :year="review.year" :view="view" :pages="paged ? [index + 2, pages.length + 1] : null" />
      </article>
    </div>
  </div>
</template>

<style src="./annualReport.css"></style>
<style src="./annualCharts.css"></style>
<style src="./annualShares.css"></style>
