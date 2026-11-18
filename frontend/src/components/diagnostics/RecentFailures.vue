<script setup>
import DiagnosticsDrawer from "./DiagnosticsDrawer.vue";
import { getRecentRequestSummaries } from "@/services/clientApi";
import { appState } from "@/state/appState";
import {
  formatSummaryTime,
  requestClassLabel,
  requestOriginLabel,
  summaryChannelLabel,
} from "@/state/requestDiagnostics";
import { onMounted, onUnmounted, ref } from "vue";

// 最近失败只读进程内环形缓冲(每客户端 50 条,重启即清空);页面打开时拉取并定时刷新。
const REFRESH_INTERVAL_MS = 10000;

const props = defineProps({
  clientId: { type: String, required: true },
});

const rows = ref([]);
// diagnosticsOpen:诊断抽屉(接管页与 Cursor 页的入口都在这个区块里)。
const diagnosticsOpen = ref(false);
let refreshTimer = null;

async function refresh() {
  try {
    const items = await getRecentRequestSummaries(props.clientId);
    rows.value = Array.isArray(items) ? items : [];
  } catch (_error) {
    // 读取失败不阻塞页面,保持上一次结果。
  }
}

function channelText(row) {
  const channel = summaryChannelLabel(row, appState.providers || [], appState.modelAdapters || []);
  return [channel, row.model].filter(Boolean).join(" · ") || "—";
}

onMounted(() => {
  void refresh();
  refreshTimer = window.setInterval(refresh, REFRESH_INTERVAL_MS);
});

onUnmounted(() => {
  if (refreshTimer) window.clearInterval(refreshTimer);
});
</script>

<template>
  <section class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex flex-wrap items-baseline justify-between gap-2 border-b border-hairline bg-well/40 px-6 py-4">
      <div class="center-row gap-2">
        <span class="icon-[mdi--alert-circle-outline] text-[18px] text-accent-ink" aria-hidden="true"></span>
        <h2 class="text-[15.5px] font-semibold">最近失败</h2>
      </div>
      <span class="text-[12px] text-ink-3">只显示本次运行的最近 50 条，更早的记录见日志目录下的 requests.log</span>
    </div>
    <div class="px-6 py-5">
      <p v-if="rows.length === 0" class="text-[13.5px] text-ink-2">本次运行还没有失败的请求。</p>
      <div v-else class="max-h-[320px] overflow-y-auto">
        <table class="w-full text-left text-[13px]">
          <thead class="border-b border-hairline font-num text-[11.5px] text-ink-3">
            <tr>
              <th class="py-2.5 pr-4 font-semibold">时间</th>
              <th class="py-2.5 pr-4 font-semibold">状态码</th>
              <th class="py-2.5 pr-4 font-semibold">分类</th>
              <th class="py-2.5 pr-4 font-semibold">来源</th>
              <th class="py-2.5 font-semibold">渠道</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(row, index) in rows"
              :key="`${row.at}-${row.requestId}-${index}`"
              class="border-t border-hairline align-top transition-colors hover:bg-well/55"
              :title="row.error || ''"
            >
              <td class="whitespace-nowrap py-2.5 pr-4 font-num text-ink-2">{{ formatSummaryTime(row.at) }}</td>
              <td class="py-2.5 pr-4 font-num font-medium">{{ row.status || "—" }}</td>
              <td class="py-2.5 pr-4 font-medium text-danger-ink">{{ requestClassLabel(row.class) }}</td>
              <td class="py-2.5 pr-4 text-ink-2">{{ requestOriginLabel(row.origin) }}</td>
              <td class="min-w-0 py-2.5">
                <div class="break-all font-medium">{{ channelText(row) }}</div>
                <div v-if="row.error" class="mt-0.5 line-clamp-2 break-all font-num text-[12px] text-ink-3">{{ row.error }}</div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <button
        type="button"
        class="mt-3.5 text-[13px] font-medium text-accent-ink underline decoration-accent/35 underline-offset-[3px] outline-none hover:brightness-110 focus-visible:shadow-ring"
        @click="diagnosticsOpen = true"
      >按状态码筛选、看详情，或生成诊断信息</button>
    </div>
    <DiagnosticsDrawer :visible="diagnosticsOpen" :client-id="clientId" @close="diagnosticsOpen = false" />
  </section>
</template>
