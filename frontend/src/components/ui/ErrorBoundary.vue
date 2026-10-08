<script setup>
import { useRoute } from "vue-router";
import Button from "@/components/ui/Button.vue";
import { useErrorBoundary } from "@/composables/useErrorBoundary";
import { openLogsDirectory } from "@/services/clientApi";

// 页面级错误边界:只按路由路径复位,不用 key。用量页总览/明细、指南页签等靠 query 切换,
// 页面组件依赖「query 变化不重跑 setup」,用 key 会让这些切换整页重挂载、丢状态、重新查询。
const route = useRoute();
const { failed, retry } = useErrorBoundary(() => route.path);
</script>

<template>
  <slot v-if="!failed" />
  <div v-else role="alert" class="flex h-full min-h-0 flex-col items-start gap-3 overflow-y-auto px-6 pt-[26px] xl:px-10">
    <h1 class="text-[26px] font-semibold tracking-[-0.02em]">这一页出错了</h1>
    <p class="text-[14px] text-ink-2">可以重试，或先切到其他页面；排查时可打开日志目录查看 app.log。</p>
    <div class="center-row gap-2 pt-2">
      <Button variant="primary" @click="retry">重试</Button>
      <Button @click="openLogsDirectory">打开日志目录</Button>
    </div>
  </div>
</template>
