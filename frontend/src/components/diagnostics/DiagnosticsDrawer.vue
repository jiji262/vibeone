<script setup>
// 诊断抽屉:接管页与 Cursor 页的「最近失败」区块、设置页「本机文件」共用。
// 内容只在打开时挂载,每次打开都重新读取最近失败、清空上一次的预览。
import DiagnosticsFailures from "./DiagnosticsFailures.vue";
import DiagnosticsReport from "./DiagnosticsReport.vue";
import Drawer from "@/components/ui/Drawer.vue";

// DRAWER_WIDTH 比默认 520 宽:预览里是整行的日志原文。
const DRAWER_WIDTH = 640;

defineProps({
  visible: { type: Boolean, default: false },
  // clientId 为空时不限工具。
  clientId: { type: String, default: "" },
});
const emit = defineEmits(["close"]);
</script>

<template>
  <Drawer :visible="visible" kicker="诊断" title="最近失败与诊断信息" :width="DRAWER_WIDTH" @close="emit('close')">
    <DiagnosticsFailures :initial-client-id="clientId" />
    <DiagnosticsReport class="mt-8" />
  </Drawer>
</template>
