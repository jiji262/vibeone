<script setup>
import Button from "@/components/ui/Button.vue";

defineProps({
  busy: { type: String, default: "" },
  error: { type: String, default: "" },
});

const emit = defineEmits(["scan", "export", "settings"]);
</script>

<template>
  <div class="flex flex-wrap items-center justify-end gap-2">
    <Button variant="primary" :disabled="Boolean(busy)" @click="emit('scan')">
      <span class="icon-[mdi--refresh] text-[15px]"></span>
      {{ busy === "scan" ? "扫描中..." : "立即扫描" }}
    </Button>
    <Button variant="default" :disabled="Boolean(busy)" @click="emit('export')">
      <span class="icon-[mdi--file-document-outline] text-[15px]"></span>
      {{ busy === "export" ? "导出中..." : "导出当前筛选" }}
    </Button>
    <Button variant="default" :disabled="Boolean(busy)" @click="emit('settings')">
      <span class="icon-[mdi--head-cog-outline] text-[15px]"></span>
      用量设置
    </Button>
    <span v-if="error" class="w-full text-right text-xs text-danger-soft">{{ error }}</span>
  </div>
</template>
