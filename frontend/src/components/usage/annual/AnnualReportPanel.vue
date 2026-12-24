<script setup>
import { computed, ref } from "vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import AnnualReport from "@/components/usage/annual/AnnualReport.vue";

// 完整报告:选存成图片还是 PDF,下面就是要存下的样子。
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
// 正在画的时候换格式,画到一半的那份就没了。
function pick(value) {
  if (!props.saving) format.value = value;
}
const look = computed(() => ({ ...props.view, format: format.value }));
const kind = computed(() => `report-${format.value}`);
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
        <Button variant="primary" size="lg" :disabled="Boolean(saving)" @click="emit('save', { kind, makeContent: () => report.paint() })">
          {{ saving === kind ? "保存中…" : "保存报告…" }}
        </Button>
      </div>
    </header>
    <AnnualReport ref="report" :key="format" :review="review" :view="look" />
  </section>
</template>
