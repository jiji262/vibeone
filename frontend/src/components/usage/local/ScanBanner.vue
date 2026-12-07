<script setup>
import { computed } from "vue";

// 扫描进行中的醒目状态卡:每个来源一行粗进度条 + 计数 + 百分比 + ETA。
// 首扫要跑很久,这块的职责是让用户确信「扫描正在进行、数据会边扫边出」。
// refining=快速统计已出数,横幅降调:此时扫描只是后台补全精确明细,不该再暗示"没数"。
const props = defineProps({
  rows: { type: Array, default: () => [] },
  paused: { type: Boolean, default: false },
  busy: { type: Boolean, default: false },
  refining: { type: Boolean, default: false },
  status: { type: String, default: "" },
});
defineEmits(["pause", "resume"]);

const title = computed(() => {
  if (props.paused) return "扫描已暂停";
  if (props.status === "submitting") return "正在提交扫描任务";
  if (props.status === "queued") return "扫描任务已加入队列";
  if (props.status === "running" && props.rows.length === 0) return "扫描任务已启动";
  return props.refining ? "正在后台补全精确明细" : "正在扫描本机历史";
});

const preparingOnly = computed(() => props.rows.length > 0 && props.rows.every((row) => row.preparing));

const description = computed(() => {
  if (props.paused) return "进度已保存;继续扫描会从上次停下的文件接着跑。";
  if (props.status === "submitting") return "正在向本机用量服务提交任务。";
  if (props.status === "queued") return "已有扫描正在运行;本次任务会自动接续。";
  if (props.status === "running" && props.rows.length === 0) return "任务已确认运行，正在发现本机历史文件。";
  if (preparingOnly.value) return "正在预检本机历史文件，随后按文件补全精确明细。";
  if (props.refining) return "总量数字已由快速统计给出;费用、会话数与详细记录正在按文件补全,完成后自动精确化。";
  return "正在快速统计，数字很快出现；之后每次启动只增量扫描变化的文件。";
});
</script>

<template>
  <section
    v-if="rows.length || paused || status"
    class="rounded-2xl border px-6 py-4 shadow-soft"
    :class="paused || refining ? 'border-hairline bg-well' : 'border-accent/35 bg-accent-tint'"
  >
    <div class="flex flex-wrap items-center gap-3">
      <span v-if="paused" class="icon-[mdi--pause] text-[18px] text-ink-2"></span>
      <span v-else class="icon-[mingcute--loading-fill] animate-spin text-[18px]" :class="refining ? 'text-ink-3' : 'text-accent-ink'"></span>
      <h2 class="text-[14.5px] font-semibold" :class="paused || refining ? 'text-ink' : 'text-accent-ink'">{{ title }}</h2>
      <span class="text-[12.5px]" :class="paused || refining ? 'text-ink-2' : 'text-accent-ink'">{{ description }}</span>
      <button
        type="button"
        class="center-row ml-auto h-8 gap-1.5 rounded-md border px-3.5 font-num text-[12.5px] font-medium transition-colors focus-visible:shadow-ring disabled:opacity-50"
        :class="paused ? 'border-accent bg-accent text-accent-on' : 'border-hairline bg-card text-ink shadow-soft hover:border-hairline-strong'"
        :disabled="busy"
        @click="$emit(paused ? 'resume' : 'pause')"
      >
        <span :class="paused ? 'icon-[mdi--play]' : 'icon-[mdi--pause]'" class="text-[14px]"></span>
        {{ paused ? "继续扫描" : "暂停" }}
      </button>
    </div>
    <div v-if="rows.length" class="mt-3.5 space-y-3 border-t border-hairline pt-3.5">
      <div v-for="row in rows" :key="row.sourceID">
        <div class="flex items-baseline gap-3">
          <span class="w-28 shrink-0 text-[13px] font-medium text-accent-ink">{{ row.label }}</span>
          <span v-if="row.preparing" class="rounded-badge border border-hairline bg-card px-2 py-0.5 text-[11px] font-medium text-ink-2">预检中</span>
          <span class="font-num text-[12.5px] text-accent-ink">{{ (row.preparing ? row.prepared : row.completed).toLocaleString() }} / {{ row.total.toLocaleString() }}</span>
          <span class="font-num text-[12.5px] font-semibold text-accent-ink">{{ row.percent }}%</span>
          <!-- 补全态不显示 ETA:数字已出,精确化时长不该占据焦点;速率在秒跳段与慢啃段
               之间摆动,这个外推也不可信。 -->
          <span v-if="row.etaText && !refining" class="ml-auto font-num text-[12px] text-accent-ink">{{ row.etaText }}</span>
        </div>
        <div class="mt-1.5 h-[7px] overflow-hidden rounded-full border border-hairline bg-card">
          <div
            class="h-full rounded-full bg-accent transition-[width] duration-700"
            :class="row.preparing && row.percent === 0 ? 'w-1/4 animate-pulse' : ''"
            :style="row.preparing && row.percent === 0 ? undefined : { width: `${row.percent}%` }"
          ></div>
        </div>
        <p v-if="row.lastError" class="mt-1 text-[12px] text-danger-softink">{{ row.lastError }}</p>
      </div>
    </div>
  </section>
</template>
