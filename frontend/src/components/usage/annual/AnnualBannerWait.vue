<script setup>
import { computed } from "vue";

// 第一次扫描没扫完时横幅右边的样子:年轮的位置先画上空圈,从里往外一圈圈填上,中间写正在扫的工具和进度。
// 各来源依次扫,每换一个从头填起,和用量页每个来源一条进度条是一个意思。
const props = defineProps({
  // 正在扫的来源;刚打开、还没收到进度时是 null
  row: { type: Object, default: null },
});

// 圆孔和最外圈的半径,与横幅宽 716 时画出来的年轮对得上。
const RADIUS = { hole: 150, edge: 344 };
const RINGS = 14;
const WHOLE = 100;

const rings = Array.from({ length: RINGS }, (_, index) => RADIUS.hole + ((RADIUS.edge - RADIUS.hole) * index) / (RINGS - 1));
// 预检只是逐个看文件有没有变,还没开始读。
const percent = computed(() => (props.row && !props.row.preparing ? props.row.percent : null));
const filled = computed(() => Math.round(((percent.value ?? 0) / WHOLE) * RINGS));
</script>

<template>
  <div
    role="progressbar"
    aria-label="正在扫描本机用量"
    aria-valuemin="0"
    aria-valuemax="100"
    :aria-valuenow="percent ?? undefined"
    class="relative min-w-0 flex-1 overflow-hidden"
  >
    <div class="absolute left-1/2 top-1/2 size-0 max-lg:scale-[0.72]">
      <span
        v-for="(radius, index) in rings"
        :key="radius"
        class="absolute rounded-full border transition-colors duration-700"
        :class="index < filled ? 'border-accent' : 'border-hairline'"
        :style="{ width: `${radius * 2}px`, height: `${radius * 2}px`, left: `${-radius}px`, top: `${-radius}px` }"
      ></span>
    </div>
    <div class="absolute inset-0 flex flex-col items-center justify-center gap-1">
      <span v-if="percent === null" class="icon-[mingcute--loading-fill] animate-spin text-[30px] text-ink-2 motion-reduce:animate-none" aria-hidden="true"></span>
      <span v-else class="font-num text-[42px] font-semibold leading-none tracking-[-0.03em] text-ink">{{ percent }}%</span>
      <span v-if="row" class="text-[13px] text-ink-2">{{ row.label }}</span>
    </div>
  </div>
</template>
