<script setup>
import { USAGE_CONVERTING_TEXT } from "@/state/usageLegacyDatabase";
</script>

<template>
  <section class="flex flex-wrap items-center gap-3 rounded-2xl border border-hairline bg-well px-6 py-4 shadow-soft">
    <span class="icon-[mingcute--loading-fill] animate-spin text-[18px] text-ink-3"></span>
    <h2 class="text-[14.5px] font-semibold text-ink">正在转换用量库</h2>
    <span class="text-[12.5px] text-ink-2">{{ USAGE_CONVERTING_TEXT }}</span>
  </section>
</template>
