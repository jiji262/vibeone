<script setup>
import { computed, nextTick, onBeforeUnmount, ref } from "vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import AnnualReport from "@/components/usage/annual/AnnualReport.vue";
import AnnualShareLink from "@/components/usage/annual/AnnualShareLink.vue";

// 完整报告:选存成图片还是 PDF,或者把长图放到临时链接里;下面就是存下的、别人看到的样子。
const props = defineProps({
  review: { type: Object, required: true },
  view: { type: Object, required: true }, // { locale, theme, figure, showCost },与分享图共用
  // 正在保存的种类,空串表示没有
  saving: { type: String, default: "" },
});
const emit = defineEmits(["save"]);

const FORMATS = [
  { value: "image", label: "长图" },
  { value: "pdf", label: "PDF" },
];

const format = ref("image");
const report = ref(null);
// 正在画要放到链接里的长图
const painting = ref(false);
const drawing = computed(() => Boolean(props.saving) || painting.value);
// 正在画的时候换格式,画到一半的那份就没了。
function pick(value) {
  if (!drawing.value) format.value = value;
}
const look = computed(() => ({ ...props.view, format: format.value }));
const kind = computed(() => `report-${format.value}`);

// 链接里的报告长什么样由这些决定,少一样都会让人以为链接已经跟着变了。价格表更新以后 token 不变、费用会变。
const shareLook = computed(() => JSON.stringify([props.review.year, props.review.totals, props.view]));
const shareTitle = computed(() => String(`${props.review.year} 年度回顾`));
let left = false;
onBeforeUnmount(() => { left = true; });
// 画到一半离开了这一页就返回空串:页面没了画不出来,也不该再弹一个失败提示。
async function makeShareImage() {
  painting.value = true;
  try {
    // 链接里放的是长图:正看着 PDF 时先换回来,页面上看到的就是别人看到的。
    format.value = "image";
    await nextTick();
    const { images } = await report.value.paint();
    return left ? "" : images[0];
  } catch (error) {
    if (left) return "";
    throw error;
  } finally {
    painting.value = false;
  }
}
</script>

<template>
  <section class="atr-surface-stage rounded-3xl border border-hairline p-8 lg:p-10">
    <header class="mb-9 flex flex-wrap items-center justify-between gap-x-10 gap-y-4">
      <div>
        <h2 class="text-[22px] font-semibold tracking-[-0.018em] text-ink">完整报告</h2>
        <p class="mt-0.5 text-[14px] text-ink-2">图案、底色和费用跟分享图选的一样。</p>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <SegmentedControl :model-value="format" :options="FORMATS" aria-label="报告格式" @update:model-value="pick" />
        <Button variant="primary" size="lg" :disabled="drawing" @click="emit('save', { kind, makeContent: () => report.paint() })">
          {{ saving === kind ? "保存中…" : "保存报告…" }}
        </Button>
      </div>
    </header>
    <AnnualShareLink :look="shareLook" :title="shareTitle" :make-image="makeShareImage" :disabled="drawing" />
    <AnnualReport ref="report" :key="format" :review="review" :view="look" />
  </section>
</template>
