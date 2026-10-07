<script setup>
import { useMinuteClock } from "@/composables/useMinuteClock";
import { modelTestAgeText, modelTestStaleLabel, modelTestStaleReason } from "@/state/modelTestFreshness";
import { computed } from "vue";

// 模型行的「测于 N 前」与过期标记（C20）：测速结果会跨重启保留，旧结果要一眼看得出来。
// 只在成功 / 失败两种终态显示；检测中与待检测不显示。
const props = defineProps({
  row: { type: Object, required: true },
});

const now = useMinuteClock();
const settled = computed(() => props.row.status === "success" || props.row.status === "error");
const ageText = computed(() => (settled.value ? modelTestAgeText(props.row.result?.testedAt, now.value) : ""));
const staleLabel = computed(() => (settled.value
  ? modelTestStaleLabel(modelTestStaleReason(props.row.result, props.row.requestHash, now.value))
  : ""));
</script>

<template>
  <span v-if="ageText" class="center-row shrink-0 gap-2 font-num text-[12.5px] text-ink-3">
    {{ ageText }}
    <span v-if="staleLabel" class="bg-chip px-2 py-1 text-[11.5px] font-medium text-ink-3">{{ staleLabel }}</span>
  </span>
</template>
