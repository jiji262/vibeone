<script setup>
import { computed, onMounted, watch } from "vue";
import { useRouter } from "vue-router";
import { useAnnualBanner } from "@/composables/useAnnualBanner";
import { copySheet, posterFonts } from "@/composables/usePosterSheets";
import { useLocale } from "@/i18n/runtime";
import { keepClauses, usageTip } from "@/state/annualFormat.js";
import { posterContent } from "@/state/annualPoster.js";
import { BAND_SIZE, drawBand } from "@/utils/annualPoster/poster.js";

// 用量页上的年度回顾横幅:右边是自己这一年的年轮横着切下的一条,中间写着合计,点哪里都能进年度回顾。
// 底色固定用夜幕,和分享图默认的样子一致,不跟应用主题走。
const props = defineProps({
  // 看明细时只藏起来、不卸载:卸载了,切回总览又要重读一遍全年的账本
  shown: { type: Boolean, required: true },
  scanning: { type: Boolean, required: true },
});

// 窗口宽、窄时年轮各显示多大。两张都画好,由样式决定露出哪张;缩放位图会起摩尔纹,所以不靠样式缩。
const SIZES = [
  { width: 716, shownAt: "max-lg:hidden" },
  { width: 516, shownAt: "lg:hidden" },
];

const router = useRouter();
const { locale } = useLocale();
const { review, entering, close } = useAnnualBanner(() => props.scanning);
const poster = computed(() => review.value
  && posterContent(review.value, { figure: "rings", theme: "night", showCost: true, locale: locale.value }));
const title = computed(() => `你的 ${review.value.year} 年轮`);
const reading = computed(() => keepClauses(poster.value.notes[0], locale.value));
const totals = computed(() => usageTip("", review.value.totals, { locale: locale.value, showCost: true }));

const canvases = {};
const sheet = document.createElement("canvas");
async function draw() {
  await posterFonts();
  // 等字体的工夫里横幅可能已经关掉
  const shown = SIZES.filter(({ width }) => canvases[width]);
  if (!shown.length) return;
  drawBand(sheet, poster.value);
  shown.forEach(({ width }) => copySheet(canvases[width], sheet, width));
}
onMounted(draw);
watch(poster, draw, { flush: "post" });

const open = () => { void router.push("/usage/annual"); };
</script>

<template>
  <section
    v-if="review"
    v-show="shown"
    data-theme="night"
    class="relative flex h-[200px] cursor-pointer overflow-hidden rounded-2xl border border-hairline bg-canvas text-ink shadow-soft"
    :class="{ 'annual-banner-enter': entering }"
    @click="open"
  >
    <div class="flex w-[214px] shrink-0 flex-col items-start justify-center pl-[24px] lg:w-[326px] lg:pl-[36px]">
      <h2 class="text-[22px] font-semibold leading-[1.2] tracking-[-0.02em] [text-wrap:balance] [word-break:keep-all] lg:text-[29px]">{{ title }}</h2>
      <p class="mt-2 text-[13px] leading-[1.55] text-ink-2 [overflow-wrap:anywhere] [text-wrap:balance] [word-break:keep-all] lg:text-[14px]">{{ reading }}</p>
      <button
        type="button"
        class="mt-4 h-[38px] cursor-pointer whitespace-nowrap rounded-md bg-ink px-[18px] text-[14px] font-semibold text-canvas outline-none transition hover:bg-ink-1 focus-visible:shadow-ring"
        @click.stop="open"
      >打开年度回顾</button>
    </div>
    <div class="relative min-w-0 flex-1 overflow-hidden" role="img" :aria-label="totals">
      <canvas
        v-for="size in SIZES"
        :key="size.width"
        :ref="(element) => { canvases[size.width] = element; }"
        class="absolute left-1/2 top-1/2 max-w-none -translate-x-1/2 -translate-y-1/2"
        :class="size.shownAt"
        :style="{ width: `${size.width}px`, height: `${(size.width * BAND_SIZE.height) / BAND_SIZE.width}px` }"
        @animationend="entering = false"
      ></canvas>
    </div>
    <button
      type="button"
      class="absolute right-3 top-3 grid size-[28px] cursor-pointer place-items-center rounded-full bg-canvas/75 text-ink-1 outline-none transition hover:bg-canvas hover:text-ink focus-visible:shadow-ring"
      aria-label="关闭，这一年不再显示"
      title="关闭，这一年不再显示"
      @click.stop="close"
    >
      <span class="icon-[ic--round-close] text-[15px]" aria-hidden="true"></span>
    </button>
  </section>
</template>

<style>
/* 第一次出现时撑开位置,年轮从圆心长出来。放完就去掉类名:藏起来再露出来时,浏览器会把动画重放一遍。 */
@keyframes annual-banner-open {
  from { height: 0; margin-bottom: -1.25rem; opacity: 0; }
}
@keyframes annual-banner-grow {
  from { clip-path: circle(0% at 50% 47%); }
  to { clip-path: circle(76% at 50% 47%); }
}
.annual-banner-enter { animation: annual-banner-open 420ms cubic-bezier(0.4, 0, 0.2, 1); }
.annual-banner-enter canvas { animation: annual-banner-grow 1100ms cubic-bezier(0.22, 1, 0.36, 1); }
@media (prefers-reduced-motion: reduce) {
  .annual-banner-enter,
  .annual-banner-enter canvas { animation: none; }
}
</style>
