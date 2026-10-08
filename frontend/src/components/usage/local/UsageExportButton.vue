<script setup>
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { exportRequest } from "@/state/usageDashboard";
import { createUsageSettingsStore } from "@/state/usageSettings";
import { ref } from "vue";

// 用量页「导出…」:按当前时间范围与筛选生成 CSV,再由 Go 侧弹系统保存框另存——保存路径不经前端。
// 导出的是会话与请求明细(internal/usage/store/export_encode.go),口径与统计卡片不同,按钮说明里写明。
const props = defineProps({
  query: { type: Object, required: true },
});

const message = useMessage();
const store = createUsageSettingsStore();
const busy = ref(false);

async function handleExport() {
  if (busy.value) return;
  busy.value = true;
  try {
    const request = exportRequest(props.query);
    const path = await store.saveExport(request.filter, request.format);
    if (path) message.success(`已导出到 ${path}`);
    if (path === null) {
      await showModal({
        title: "导出失败",
        content: `${store.error}\n\n正在扫描时，导出要排队等待，可能因此超时；可以稍后重试。`,
        showCancel: false,
      });
    }
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <Button
    variant="secondary"
    :disabled="busy"
    title="把当前时间范围与筛选下的会话与请求明细导出为 CSV；口径与上方统计卡片不同"
    @click="handleExport"
  >
    <span class="icon-[mdi--tray-arrow-down] text-[16px]"></span>
    {{ busy ? "导出中…" : "导出…" }}
  </Button>
</template>
