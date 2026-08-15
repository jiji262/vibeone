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
  <section class="flex flex-col rounded-3xl bg-card px-[26px] pb-4 pt-5 shadow-card">
    <div class="flex items-center gap-3">
      <span class="icon-[mdi--file-document-outline] text-[17px] text-ink-2"></span>
      <h2 class="text-[15px] font-medium text-ink">详细记录</h2>
      <span class="ml-auto font-num text-[12px] text-ink-3">{{ pagerText }}</span>
    </div>

    <div v-if="error" class="mt-3 rounded-xl bg-danger-tint px-3 py-2 text-[13px] text-danger-deepink">{{ error }}</div>

    <div class="mt-3 overflow-x-auto">
      <table class="w-full min-w-[760px] border-collapse">
        <thead>
          <tr class="border-b border-hairline text-left font-num text-[11.5px] tracking-wide text-ink-3">
            <th class="py-2 pr-3 font-medium">日期 ↓</th>
            <th class="py-2 pr-3 font-medium">终端</th>
            <th class="py-2 pr-3 font-medium">工具</th>
            <th class="py-2 pr-3 font-medium">模型</th>
            <th class="py-2 pr-3 font-medium">项目</th>
            <th class="py-2 pr-3 text-right font-medium">输入 TOKEN</th>
            <th class="py-2 pr-3 text-right font-medium">输出 TOKEN</th>
            <th class="py-2 pr-3 text-right font-medium">缓存 TOKEN</th>
            <th class="py-2 text-right font-medium">预估费用</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="(row, index) in rows"
            :key="index"
            class="border-b border-hairline text-[13px] last:border-0 hover:bg-well"
          >
            <td class="whitespace-nowrap py-2.5 pr-3 font-num text-ink-1">{{ row.dateText }}</td>
            <td class="max-w-[120px] truncate py-2.5 pr-3 font-num text-ink-2" :title="row.terminal">{{ row.terminal || "—" }}</td>
            <td class="py-2.5 pr-3">
              <span class="inline-block rounded bg-chip px-2 py-0.5 font-num text-[11.5px] text-ink-1">{{ row.sourceTool }}</span>
            </td>
            <td class="max-w-[220px] truncate py-2.5 pr-3 font-num text-ink" :title="row.model">{{ row.model }}</td>
            <td class="max-w-[160px] truncate py-2.5 pr-3 font-num text-ink-2" :title="row.project">{{ row.project || "—" }}</td>
            <td class="py-2.5 pr-3 text-right font-num text-ink-1">{{ row.inputText }}</td>
            <td class="py-2.5 pr-3 text-right font-num font-medium text-ink">{{ row.outputText }}</td>
            <td class="py-2.5 pr-3 text-right font-num text-ink-3">{{ row.cacheText }}</td>
            <td class="py-2.5 text-right font-num font-medium text-accent-ink">{{ row.costText }}</td>
          </tr>
          <tr v-if="!loading && rows.length === 0">
            <td colspan="9" class="py-8 text-center text-[13px] text-ink-3">此范围内没有记录。调宽时间范围,或点「立即扫描」采集本地历史。</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="hasPrev || hasNext" class="mt-3 flex items-center justify-end gap-2">
      <button
        type="button"
        class="center-row h-8 gap-1 rounded px-3 font-num text-[12.5px] text-ink-2 hover:text-ink disabled:opacity-40"
        :disabled="!hasPrev || loading"
        @click="prev"
      >上一页</button>
      <button
        type="button"
        class="center-row h-8 gap-1 rounded bg-chip px-3 font-num text-[12.5px] text-ink-1 hover:text-ink disabled:opacity-40"
        :disabled="!hasNext || loading"
        @click="next"
      >下一页</button>
    </div>
  </section>
</template>
