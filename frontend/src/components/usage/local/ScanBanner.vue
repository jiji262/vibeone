<script setup>
// 扫描进行中的醒目状态卡:每个来源一行粗进度条 + 计数 + 百分比 + ETA。
// 首扫要跑很久,这块的职责是让用户确信「扫描正在进行、数据会边扫边出」。
defineProps({
  rows: { type: Array, default: () => [] },
});
</script>

<template>
  <section v-if="rows.length" class="rounded-3xl bg-accent-tint px-[26px] py-5">
    <div class="flex items-center gap-3">
      <span class="icon-[mingcute--loading-fill] animate-spin text-[18px] text-accent-ink"></span>
      <h2 class="text-[15px] font-medium text-accent-deep">正在扫描本地历史</h2>
      <span class="text-[12.5px] text-accent-ink">首次全量扫描较慢,数据会边扫边出;之后每次启动只增量扫描变化的文件。</span>
    </div>
    <div class="mt-4 space-y-3">
      <div v-for="row in rows" :key="row.sourceID">
        <div class="flex items-baseline gap-3">
          <span class="w-28 shrink-0 text-[13px] font-medium text-accent-deep">{{ row.label }}</span>
          <span class="font-num text-[12.5px] text-accent-ink">{{ row.completed.toLocaleString() }} / {{ row.total.toLocaleString() }}</span>
          <span class="font-num text-[12.5px] text-accent-ink">{{ row.percent }}%</span>
          <span v-if="row.etaText" class="ml-auto font-num text-[12px] text-accent-ink">{{ row.etaText }}</span>
        </div>
        <div class="mt-1.5 h-2 overflow-hidden rounded-full bg-card">
          <div class="h-full rounded-full bg-accent transition-[width] duration-700" :style="{ width: `${row.percent}%` }"></div>
        </div>
        <p v-if="row.lastError" class="mt-1 text-[12px] text-danger-softink">{{ row.lastError }}</p>
      </div>
    </div>
  </section>
</template>
