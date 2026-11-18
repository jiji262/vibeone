<script setup>
// 诊断抽屉上半部分:最近失败。筛选交给 Go 侧在整个环形缓冲上做(不是只筛当前显示的几条),
// 点一行展开详情。只读内存里的摘要,已脱敏,重启即清空。
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { listRecentRequestSummaries } from "@/services/diagnosticsApi";
import { appState } from "@/state/appState";
import {
  DIAGNOSTIC_CLIENT_OPTIONS,
  DIAGNOSTIC_STATUS_OPTIONS,
  diagnosticClientName,
  summaryDetailRows,
} from "@/state/diagnosticsView";
import { formatSummaryTime, requestClassLabel } from "@/state/requestDiagnostics";
import { computed, ref, watch } from "vue";

const props = defineProps({
  initialClientId: { type: String, default: "" },
});

const SECTION_TITLE = "font-num text-[11.5px] font-medium tracking-[0.14em] text-ink-2";

const clientId = ref(props.initialClientId);
const status = ref("");
const rows = ref([]);
const selected = ref(null);
const loading = ref(false);
const error = ref("");

const detailRows = computed(() => summaryDetailRows(selected.value, appState.providers || [], appState.modelAdapters || []));

async function refresh() {
  loading.value = true;
  error.value = "";
  try {
    const items = await listRecentRequestSummaries({ clientId: clientId.value, status: status.value });
    rows.value = Array.isArray(items) ? items : [];
  } catch (_error) {
    rows.value = [];
    error.value = "读取最近失败出错，请稍后重试。";
  } finally {
    loading.value = false;
    selected.value = null;
  }
}

function toggle(row) {
  selected.value = selected.value === row ? null : row;
}

watch([clientId, status], refresh, { immediate: true });
</script>

<template>
  <section>
    <h3 :class="SECTION_TITLE">最近失败</h3>
    <div class="mt-3 flex flex-wrap gap-2">
      <SegmentedControl v-model="clientId" :options="DIAGNOSTIC_CLIENT_OPTIONS" aria-label="按工具筛选" />
      <SegmentedControl v-model="status" :options="DIAGNOSTIC_STATUS_OPTIONS" aria-label="按状态码筛选" />
    </div>

    <p v-if="error" class="mt-3 text-[13px] text-danger-ink" role="alert">{{ error }}</p>
    <p v-else-if="rows.length === 0" class="mt-3 text-[13px] text-ink-2">{{ loading ? "读取中..." : "没有符合条件的失败请求。" }}</p>
    <ul v-else class="mt-3 max-h-[300px] overflow-y-auto rounded-xl border border-hairline bg-well/20">
      <li v-for="(row, index) in rows" :key="`${row.at}-${row.requestId}-${index}`" class="border-t border-hairline first:border-t-0">
        <button
          type="button"
          class="grid w-full grid-cols-[112px_44px_minmax(0,1fr)] items-baseline gap-x-3 px-3.5 py-2.5 text-left text-[13px] outline-none transition-colors hover:bg-well focus-visible:shadow-ring"
          :class="selected === row ? 'bg-well' : ''"
          :aria-expanded="selected === row"
          @click="toggle(row)"
        >
          <span class="font-num text-[12.5px] text-ink-2">{{ formatSummaryTime(row.at) }}</span>
          <span class="font-num">{{ row.status || "—" }}</span>
          <span class="min-w-0 truncate">
            <span class="text-danger-ink">{{ requestClassLabel(row.class) }}</span>
            <span class="text-ink-3"> · {{ diagnosticClientName(row.client) }}</span>
            <span v-if="row.model" class="font-num text-[12.5px] text-ink-2"> · {{ row.model }}</span>
          </span>
        </button>
        <dl
          v-if="selected === row"
          class="grid grid-cols-[88px_minmax(0,1fr)] gap-x-3 gap-y-1.5 border-t border-hairline bg-well px-3.5 py-3 text-[12.5px] leading-[1.55]"
        >
          <template v-for="item in detailRows" :key="item.key">
            <dt class="text-ink-2">{{ item.label }}</dt>
            <dd class="min-w-0 break-all" :class="item.mono ? 'font-num' : ''">{{ item.value }}</dd>
          </template>
        </dl>
      </li>
    </ul>
    <p class="mt-2 text-[12.5px] leading-[1.6] text-ink-2 [text-wrap:pretty]">只保留本次运行每个工具最近 50 条失败，重启后清空；更早的记录见日志目录下的 requests.log。</p>
  </section>
</template>
