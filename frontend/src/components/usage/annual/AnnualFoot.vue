<script setup>
import { computed } from "vue";
import { CODE_MODULES, CODE_QUIET, CODE_RUNS, REPO_LABEL } from "@/utils/annualPoster/repoCode.js";
import { POSTER_THEMES } from "@/utils/annualPoster/palette.js";

// 报告的落款:长图结尾是名字、仓库链接和二维码;PDF 每页是一行页脚,二维码在封面上。
const props = defineProps({
  year: { type: Number, required: true },
  view: { type: Object, required: true },
  // [第几页, 共几页],只有 PDF 有
  pages: { type: Array, default: null },
});

const title = computed(() => `${props.year} 年度回顾`);
const colors = computed(() => POSTER_THEMES[props.view.theme]);
// 浅色底本身就是二维码要的留白;深色底上垫一块浅色的,四周要自己留够。
const box = computed(() => {
  const quiet = colors.value.plate ? CODE_QUIET : 0;
  const size = CODE_MODULES + 2 * quiet;
  return `${-quiet} ${-quiet} ${size} ${size}`;
});
const code = CODE_RUNS.map(([x, y, length]) => `M${x} ${y}h${length}v1h${-length}z`).join("");
</script>

<template>
  <footer :class="pages ? 'ar-page-foot' : 'ar-colophon'">
    <div>
      <p class="ar-brand">
        <svg class="ar-mark" viewBox="168 364 688 256" aria-hidden="true">
          <path class="ar-mark-side" d="M168 564h200v56h-200zM656 564h200v56h-200z" />
          <path class="ar-mark-beat" d="M368 364h288v256h-56v-200h-176v200h-56z" />
        </svg>VibeOne
      </p>
      <template v-if="!pages">
        <p>免费开源，扫码看项目</p>
        <p class="ar-repo">{{ REPO_LABEL }}</p>
      </template>
    </div>
    <svg v-if="!pages" class="ar-code" :viewBox="box" :style="{ background: colors.plate, fill: colors.code }" role="img" aria-label="项目二维码"><path :d="code" /></svg>
    <template v-else>
      <span>{{ title }}</span>
      <span class="ar-repo" data-repo>{{ REPO_LABEL }}</span>
      <span class="ar-page-number">{{ pages[0] }} / {{ pages[1] }}</span>
    </template>
  </footer>
</template>
