<script setup>
import { computed, ref } from "vue";
import Button from "@/components/ui/Button.vue";
import { showModal } from "@/composables/useModal.js";
import { formatBytes, formatStorageLocation } from "@/state/usageFormat.js";

const props = defineProps({ storage: { type: Object, default: () => ({}) }, filter: { type: Object, default: () => ({}) }, scanProgress: { type: Object, default: () => ({}) }, exportProgress: { type: Object, default: null }, busy: { type: Boolean, default: false } });
const emit = defineEmits(["export", "rebuild", "delete"]);
const identityText = ref("");
const progressRows = computed(() => Object.values(props.scanProgress || {}));
function identitiesForDelete() {
  return identityText.value.split(/[\n,]/).map((value) => value.trim()).filter((value) => /^[a-z][a-z0-9_-]*:[a-zA-Z0-9._:-]+$/.test(value));
}
async function confirmDelete() {
  const identities = identitiesForDelete();
  if (!identities.length) return;
  const content = `将删除以下 CursorHub identities：\n${identities.join("\n")}\n\n只会删除本地事实、索引与 Blob 引用；源日志路径不会被删除。`;
  const approved = await showModal({ title: "删除本地用量事实", content, confirmText: "确认删除", cancelText: "取消" });
  if (approved) emit("delete", identities);
}
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <header class="border-b border-edge-soft px-4 py-3"><p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">04 · STORAGE</p><h2 class="mt-1 text-sm font-bold text-ink">存储与数据</h2><p class="mt-1 text-xs leading-5 text-ink-mute">导出沿用当前 Dashboard 筛选；重建只重算本地索引。</p></header>
    <div class="grid gap-3 px-4 py-3">
      <div class="grid grid-cols-3 gap-2 text-center font-num text-xs"><div class="border border-edge px-2 py-2"><p class="text-ink-faint">DATABASE</p><p class="mt-1 text-ink">{{ formatBytes(storage?.databaseBytes) }}</p></div><div class="border border-edge px-2 py-2"><p class="text-ink-faint">BLOBS</p><p class="mt-1 text-ink">{{ formatBytes(storage?.blobBytes) }}</p></div><div class="border border-edge px-2 py-2"><p class="text-ink-faint">FTS</p><p class="mt-1 text-ink">{{ formatBytes(storage?.ftsBytes) }}</p></div></div>
      <p v-if="storage?.approximate" class="font-num text-[10px] text-ink-faint">近似快照</p>
      <p class="font-num text-[11px] text-ink-faint">LOCATION · {{ formatStorageLocation(storage?.location) }}</p>
      <div class="flex flex-wrap gap-2"><Button variant="primary" :disabled="busy" @click="emit('export', filter)">导出当前筛选</Button><Button :disabled="busy" @click="emit('rebuild')">重建索引</Button></div>
	  <p v-if="exportProgress" class="font-num text-[11px] text-ink-mute">导出下载：{{ exportProgress.current }} / {{ exportProgress.total }} B</p>
      <div v-if="progressRows.length" class="border-t border-edge-soft pt-3"><p class="mb-1 text-xs font-semibold text-ink">扫描进度</p><p v-for="item in progressRows" :key="item.sourceID" class="font-num text-[11px] text-ink-mute">{{ item.sourceID }} · {{ item.phase || '扫描' }} · {{ item.completed || 0 }}/{{ item.total || 0 }}</p></div>
      <div class="border-t border-edge-soft pt-3"><label class="block text-xs font-semibold text-ink">定向删除</label><p class="mt-1 text-xs leading-5 text-ink-mute">输入 CursorHub identity（如 <span class="font-num">request:r1</span>）；源文件路径将被忽略。</p><textarea v-model="identityText" aria-label="待删除的 CursorHub identities" class="mt-2 min-h-[64px] w-full border border-edge bg-surface-sunken p-2 font-num text-xs text-ink outline-none focus:border-danger" placeholder="request:…&#10;session:…" /><Button class="mt-2" variant="danger" :disabled="busy" @click="confirmDelete">删除选定事实</Button></div>
    </div>
  </section>
</template>
