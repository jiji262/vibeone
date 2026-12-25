<script setup>
import { toneColor } from "@/utils/annualPoster/palette.js";

// 年度回顾的入口:左边露出一角年轮,五个颜色与分享图相同。底色固定用夜幕,和分享图默认的样子一致,不跟应用主题走。
const ARC_SIZES = [
  { radius: 11.5, width: 3 }, { radius: 17, width: 5 }, { radius: 23, width: 5 }, { radius: 29, width: 5 }, { radius: 34.5, width: 3 },
];
const ARCS = ARC_SIZES.map((arc, tone) => ({ ...arc, color: toneColor({ figure: "rings", theme: "night" }, tone, 1) }));
</script>

<template>
  <button
    type="button"
    data-theme="night"
    class="annual-button relative h-[36px] shrink-0 cursor-pointer overflow-hidden whitespace-nowrap rounded-md border border-hairline-strong bg-canvas pl-[47px] pr-[14px] text-[13.5px] font-semibold text-ink shadow-soft outline-none transition active:scale-[0.985] focus-visible:shadow-ring"
  >
    <svg viewBox="0 0 46 36" class="absolute -left-px -top-px h-[36px] w-[46px]" aria-hidden="true">
      <g>
        <circle v-for="arc in ARCS" :key="arc.radius" cx="4" cy="18" :r="arc.radius" fill="none" :stroke="arc.color" :stroke-width="arc.width" />
      </g>
    </svg>
    年度回顾
  </button>
</template>

<style>
/* 指上去时年轮再长一圈。 */
.annual-button g {
  transform-origin: 4px 18px;
  transition: transform 500ms cubic-bezier(0.16, 1, 0.3, 1);
}
.annual-button:hover g { transform: scale(1.1); }
@media (prefers-reduced-motion: reduce) {
  .annual-button g { transition: none; }
}
</style>
