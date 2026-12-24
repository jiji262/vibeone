<script setup>
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import ownKeyArt from "@/assets/illustrations/own-key.png";
import Button from "@/components/ui/Button.vue";
import Select from "@/components/ui/Select.vue";
import AnnualPosterPanel from "@/components/usage/annual/AnnualPosterPanel.vue";
import AnnualReport from "@/components/usage/annual/AnnualReport.vue";
import chartsCss from "../components/usage/annual/annualCharts.css?raw";
import reportCss from "../components/usage/annual/annualReport.css?raw";
import sharesCss from "../components/usage/annual/annualShares.css?raw";
import ConversionBanner from "@/components/usage/local/ConversionBanner.vue";
import { useAnnualReview } from "@/composables/useAnnualReview";
import { useAnnualSave } from "@/composables/useAnnualSave";
import { useLocale } from "@/i18n/runtime";
import { currentTheme } from "@/state/theme";
import { saveableReport } from "@/utils/annualReportFile.js";

// 年度回顾:上面是能存成图片的分享图,下面是能存成网页的完整报告。
const router = useRouter();
const { locale } = useLocale();
const { year, years, review, empty, cursorReadable, loading, error, converting, scanning, load } = useAnnualReview();
const { saving, save } = useAnnualSave();

const figure = ref("rings");
const showCost = ref(true);
const reportRef = ref(null);
const view = computed(() => ({ locale: locale.value, theme: currentTheme.value, figure: figure.value, showCost: showCost.value }));
const yearOptions = computed(() => years.value.map((value) => ({ label: String(value), value: String(value) })));

function savePoster({ figure: kind, dataUrl }) {
  void save({ kind, year: review.value.year, makeContent: () => dataUrl.split(",")[1] });
}

function saveReport({ dataUrl }) {
  void save({
    kind: "report", year: review.value.year,
    makeContent: () => saveableReport({
      report: reportRef.value.querySelector(".ar"), poster: dataUrl, css: reportCss + chartsCss + sharesCss,
      title: `VibeOne ${review.value.year} 年度回顾`, lang: locale.value, dark: currentTheme.value === "night",
    }),
  });
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto flex w-full max-w-[1220px] flex-col gap-5 px-7 pb-10 pt-7 xl:px-10">
        <header class="flex flex-wrap items-end justify-between gap-4">
          <div>
            <button
              type="button"
              class="center-row -ml-1 cursor-pointer gap-1 rounded px-1 text-[14px] text-ink-2 outline-none transition hover:text-ink focus-visible:shadow-ring"
              @click="router.push('/usage')"
            >
              <span class="icon-[mdi--arrow-left] text-[15px]"></span>本机用量
            </button>
            <h1 class="mt-1.5 text-[28px] font-semibold tracking-[-0.024em] text-ink">年度回顾</h1>
          </div>
          <div v-if="years.length > 1" class="w-[112px]">
            <Select :model-value="String(year)" :options="yearOptions" aria-label="年份" :disabled="loading" @update:model-value="load(Number($event))" />
          </div>
        </header>

        <ConversionBanner v-if="converting" />
        <div v-else-if="error" class="flex flex-wrap items-center gap-4 rounded-xl border border-danger-edge bg-danger-surface px-5 py-4 text-[14px] text-danger-deepink">
          <span class="min-w-0 flex-1">{{ error }}</span>
          <Button @click="load()">重试</Button>
        </div>
        <div v-else-if="empty" class="rounded-2xl border border-dashed border-dash bg-card px-8 py-14 text-center shadow-soft">
          <img :src="ownKeyArt" alt="" class="atr-art mx-auto w-[300px]" />
          <div class="mt-5 text-[19px] font-semibold tracking-[-0.015em] text-ink">{{ year }} 年还没有用量</div>
          <p class="mx-auto mt-2 max-w-[440px] text-[14px] leading-[1.7] text-ink-2">
            {{ scanning ? "正在扫描历史，扫到记录就会自动显示。" : "先到本机用量页扫描一次 Claude Code、Codex 的历史，再回来看。" }}
          </p>
          <div class="mt-5 flex justify-center"><Button @click="router.push('/usage')">去本机用量</Button></div>
        </div>

        <template v-else-if="review">
          <p v-if="scanning" class="rounded-xl border border-hairline bg-card px-5 py-3.5 text-[14px] text-ink-2">
            正在扫描新的记录，数字会自动更新，扫完再保存。
          </p>
          <p v-if="!cursorReadable" class="rounded-xl border border-hairline bg-card px-5 py-3.5 text-[14px] text-ink-2">
            Grok Build 的历史没有读出来，这份回顾不含 Grok Build。
          </p>
          <AnnualPosterPanel v-model:figure="figure" v-model:show-cost="showCost" :review="review" :saving="saving" @save-poster="savePoster" @save-report="saveReport" />
          <div ref="reportRef" class="rounded-2xl border border-hairline bg-card shadow-soft">
            <AnnualReport :review="review" :view="view" />
          </div>
        </template>

        <div v-else class="atr-surface-stage flex justify-center rounded-3xl border border-hairline p-10" aria-busy="true">
          <div class="aspect-[3/4] w-[440px] animate-pulse rounded-xl bg-track-2"></div>
        </div>
      </div>
    </div>
  </div>
</template>
