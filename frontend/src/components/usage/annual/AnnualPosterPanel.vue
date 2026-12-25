<script setup>
import { computed, ref, watch } from "vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import Switch from "@/components/ui/Switch.vue";
import { copySheet, usePosterSheets } from "@/composables/usePosterSheets";
import { useLocale } from "@/i18n/runtime";
import { posterLabel } from "@/state/annualPoster.js";
import { POSTER_THEMES } from "@/utils/annualPoster/palette.js";

// 分享图:左边是要存下的那张,右边选图案、底色、要不要带费用。这三样完整报告也跟着用。
const props = defineProps({
  review: { type: Object, required: true },
  figure: { type: String, required: true }, // rings 或 feather
  theme: { type: String, required: true }, // night 或 day,与应用的主题无关
  showCost: { type: Boolean, required: true },
  // 正在保存的种类,空串表示没有
  saving: { type: String, default: "" },
});
const emit = defineEmits(["update:figure", "update:theme", "update:showCost", "save"]);

const FIGURE_OPTIONS = [
  { value: "rings", label: "年轮" },
  { value: "feather", label: "羽毛" },
];
const THEME_OPTIONS = [
  { value: "night", label: "深色" },
  { value: "day", label: "浅色" },
];
// 与模板里的 max-w-[440px]、w-[132px] 一致。
const PREVIEW_WIDTH = 440;
const THUMB_WIDTH = 132;

const { locale } = useLocale();
const look = computed(() => ({ theme: props.theme, showCost: props.showCost, locale: locale.value }));
const { sheets, version } = usePosterSheets(() => ({ review: props.review, ...look.value }));
const paper = computed(() => ({ background: POSTER_THEMES[props.theme].background }));

const previewRef = ref(null);
const thumbs = {};

watch([version, () => props.figure], () => {
  if (!version.value) return;
  copySheet(previewRef.value, sheets[props.figure], PREVIEW_WIDTH);
  for (const { value } of FIGURE_OPTIONS) copySheet(thumbs[value], sheets[value], THUMB_WIDTH);
}, { flush: "post" });

const makeContent = () => ({ images: [sheets[props.figure].toDataURL("image/png").split(",")[1]], links: [] });
</script>

<template>
  <section class="atr-surface-stage grid gap-10 rounded-3xl border border-hairline p-8 lg:grid-cols-[minmax(0,440px)_minmax(300px,1fr)] lg:gap-14 lg:p-10">
    <div class="mx-auto w-full max-w-[440px] self-center overflow-hidden rounded-xl shadow-raise" :style="paper">
      <canvas
        :key="`${figure}-${review.year}`"
        ref="previewRef"
        role="img"
        :aria-label="posterLabel(review, look)"
        class="annual-poster block w-full"
        :class="`annual-poster-${figure}`"
      ></canvas>
    </div>

    <div class="flex min-w-0 flex-col justify-center gap-8">
      <div role="radiogroup" aria-label="图案" class="flex flex-wrap gap-5">
        <button
          v-for="option in FIGURE_OPTIONS"
          :key="option.value"
          type="button"
          role="radio"
          :aria-checked="figure === option.value"
          class="group cursor-pointer rounded-lg text-center outline-none"
          @click="emit('update:figure', option.value)"
        >
          <span
            class="block overflow-hidden rounded-lg border-2 transition group-focus-visible:shadow-ring"
            :class="figure === option.value ? 'border-accent' : 'border-hairline group-hover:border-hairline-strong'"
            :style="paper"
          >
            <canvas :ref="(element) => { thumbs[option.value] = element; }" class="block w-[132px]"></canvas>
          </span>
          <span class="mt-2 block text-[14.5px]" :class="figure === option.value ? 'font-semibold text-ink' : 'text-ink-2'">{{ option.label }}</span>
        </button>
      </div>

      <div class="flex max-w-[360px] flex-col gap-4 text-[14.5px] text-ink">
        <div class="flex min-h-[36px] items-center justify-between gap-6">
          <span>底色</span>
          <SegmentedControl :model-value="theme" :options="THEME_OPTIONS" aria-label="底色" @update:model-value="emit('update:theme', $event)" />
        </div>
        <div class="flex min-h-[36px] items-center justify-between gap-6">
          <span>显示费用</span>
          <Switch bare label="显示费用" :enabled="showCost" @change="emit('update:showCost', $event)" />
        </div>
      </div>

      <div class="flex flex-col gap-3.5">
        <div>
          <Button variant="primary" size="lg" :disabled="Boolean(saving) || !version" @click="emit('save', { kind: figure, makeContent })">
            {{ saving === figure ? "保存中…" : "保存分享图…" }}
          </Button>
        </div>
        <p class="max-w-[30em] text-[13px] leading-[1.65] text-ink-2">
          里面没有项目名、文件路径、对话内容和渠道名。保存时只写到你选的位置，不会上传。
        </p>
      </div>
    </div>
  </section>
</template>

<style>
/* 打开时从圆心(年轮)或羽根(羽毛)长出来,只放一次。 */
@keyframes annual-poster-rings {
  from { clip-path: circle(0% at 50% 47.5%); }
  to { clip-path: circle(76% at 50% 47.5%); }
}
@keyframes annual-poster-feather {
  from { clip-path: inset(100% 0 0 0); }
  to { clip-path: inset(0 0 0 0); }
}
.annual-poster-rings { animation: annual-poster-rings 1100ms cubic-bezier(0.22, 1, 0.36, 1); }
.annual-poster-feather { animation: annual-poster-feather 1100ms cubic-bezier(0.22, 1, 0.36, 1); }
@media (prefers-reduced-motion: reduce) {
  .annual-poster { animation: none; }
}
</style>
