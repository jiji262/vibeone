<script setup>
import { computed, ref, watch } from "vue";
import { localRecordRows, recordsPagerText } from "@/state/usageLocalModel.js";

const PAGE_SIZE = 100;

const props = defineProps({
  api: { type: Object, required: true },
  filter: { type: Object, required: true },
});

const items = ref([]);
const total = ref(0);
const offset = ref(0);
const cursors = ref([""]);
const loading = ref(false);
const error = ref("");

const rows = computed(() => localRecordRows(items.value));
const pagerText = computed(() => recordsPagerText(offset.value, items.value.length, total.value));
const hasPrev = computed(() => cursors.value.length > 1);
const hasNext = computed(() => offset.value + items.value.length < total.value);

async function load(cursor) {
  loading.value = true;
  error.value = "";
  try {
    const result = await props.api.dailyRecords({ filter: props.filter, cursor, limit: PAGE_SIZE });
    items.value = result.items;
    total.value = result.total;
    offset.value = cursor ? Number(cursor) : 0;
    return result;
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause);
    return null;
  } finally {
    loading.value = false;
  }
}

async function next() {
  const cursor = String(offset.value + items.value.length);
  if (await load(cursor)) cursors.value.push(cursor);
}

function prev() {
  if (cursors.value.length < 2) return;
  cursors.value.pop();
  void load(cursors.value.at(-1));
}

watch(() => props.filter, () => {
  cursors.value = [""];
  void load("");
}, { immediate: true, deep: true });
</script>

<template>
  <section class="flex flex-col overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft">
    <div class="flex items-center gap-3 border-b border-hairline bg-well/40 px-6 py-4">
      <span class="icon-[mdi--file-document-outline] text-[18px] text-accent-ink"></span>
      <h2 class="text-[15px] font-semibold text-ink">详细记录</h2>
      <span class="ml-auto font-num text-[12px] text-ink-3">{{ pagerText }}</span>
    </div>

    <div v-if="error" class="mx-6 mt-3 rounded-lg border border-danger-edge bg-danger-surface px-3.5 py-2.5 text-[13px] text-danger-deepink">{{ error }}</div>

    <div class="overflow-x-auto">
      <table class="w-full min-w-[780px] border-collapse">
        <thead>
          <tr class="border-b border-hairline bg-well/35 text-left font-num text-[11px] tracking-[0.06em] text-ink-3">
            <th class="py-3 pl-6 pr-3 font-semibold">日期 ↓</th>
            <th class="py-3 pr-3 font-semibold">终端</th>
            <th class="py-3 pr-3 font-semibold">工具</th>
            <th class="py-3 pr-3 font-semibold">模型</th>
            <th class="py-3 pr-3 font-semibold">项目</th>
            <th class="py-3 pr-3 text-right font-semibold">输入 TOKEN</th>
            <th class="py-3 pr-3 text-right font-semibold">输出 TOKEN</th>
            <th class="py-3 pr-3 text-right font-semibold">缓存 TOKEN</th>
            <th class="py-3 pr-6 text-right font-semibold">预估费用</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="(row, index) in rows"
            :key="index"
            class="border-b border-hairline text-[13px] transition-colors last:border-0 hover:bg-well/65"
          >
            <td class="whitespace-nowrap py-3 pl-6 pr-3 font-num text-ink-1">{{ row.dateText }}</td>
            <td class="max-w-[120px] truncate py-3 pr-3 font-num text-ink-2" :title="row.terminal">{{ row.terminal || "—" }}</td>
            <td class="py-3 pr-3">
              <span class="inline-block rounded-badge border border-hairline bg-well px-2.5 py-0.5 font-num text-[11.5px] font-medium text-ink">{{ row.sourceTool }}</span>
            </td>
            <td class="max-w-[220px] truncate py-3 pr-3 font-num font-medium text-ink" :title="row.model">{{ row.model }}</td>
            <td class="max-w-[160px] truncate py-3 pr-3 font-num text-ink-2" :title="row.project">{{ row.project || "—" }}</td>
            <td class="py-3 pr-3 text-right font-num text-ink-1">{{ row.inputText }}</td>
            <td class="py-3 pr-3 text-right font-num font-medium text-ink">{{ row.outputText }}</td>
            <td class="py-3 pr-3 text-right font-num text-cache-ink">{{ row.cacheText }}</td>
            <td class="py-3 pr-6 text-right font-num font-semibold text-cost-ink">{{ row.costText }}</td>
          </tr>
          <tr v-if="!loading && rows.length === 0">
            <td colspan="9" class="py-12 text-center text-[13.5px] text-ink-2">此范围内没有记录。调宽时间范围,或点「立即扫描」采集本机历史。</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="hasPrev || hasNext" class="flex items-center justify-end gap-2 border-t border-hairline bg-foot px-6 py-3.5">
      <button
        type="button"
        class="center-row h-8 gap-1 rounded-md border border-hairline bg-card px-3.5 font-num text-[12.5px] font-medium text-ink-2 shadow-soft transition-colors hover:border-hairline-strong hover:text-ink focus-visible:shadow-ring disabled:opacity-40"
        :disabled="!hasPrev || loading"
        @click="prev"
      >上一页</button>
      <button
        type="button"
        class="center-row h-8 gap-1 rounded-md border border-hairline-strong bg-card px-3.5 font-num text-[12.5px] font-medium text-ink shadow-soft transition-colors hover:bg-well focus-visible:shadow-ring disabled:opacity-40"
        :disabled="!hasNext || loading"
        @click="next"
      >下一页</button>
    </div>
  </section>
</template>
