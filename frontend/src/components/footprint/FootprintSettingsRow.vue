<script setup>
// 设置页「本机文件」分区的一行:打开「VibeOne 改过的地方」抽屉。
import FootprintDrawer from "./FootprintDrawer.vue";
import Button from "@/components/ui/Button.vue";
import { ref } from "vue";

const open = ref(false);
</script>

<template>
  <div class="flex min-h-[56px] items-center gap-4 border-t border-hairline px-6 py-2.5">
    <span class="min-w-0">
      <span class="block text-[14px]">VibeOne 改过的地方</span>
      <span class="block text-[12.5px] text-ink-2">接管、Grok Build 代理设置与证书；可以全部还原或卸载前清理</span>
    </span>
    <Button class="ml-auto" variant="secondary" size="sm" @click="open = true">查看</Button>
    <FootprintDrawer :visible="open" @close="open = false" />
  </div>
</template>
