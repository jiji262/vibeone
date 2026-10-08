<script setup>
// 设置页「本机文件」分区的一行:打开诊断抽屉(不限工具)。
import DiagnosticsDrawer from "./DiagnosticsDrawer.vue";
import Button from "@/components/ui/Button.vue";
import { ref } from "vue";

const open = ref(false);
</script>

<template>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">诊断信息</span>
      <span class="block text-[12.5px] text-ink-2">最近失败的请求，以及可以先预览再复制或另存的诊断信息；只在本机生成</span>
    </span>
    <Button class="ml-auto" variant="secondary" size="sm" @click="open = true">查看</Button>
    <DiagnosticsDrawer :visible="open" @close="open = false" />
  </div>
</template>
