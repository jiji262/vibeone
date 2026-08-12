<script setup>
import Button from "@/components/ui/Button.vue";
import { computed, onUnmounted, ref, watch } from "vue";
import { artifactEvidenceStages, artifactIDs, artifactText } from "./requestArtifacts";

const props = defineProps({
  requestId: { type: String, required: true },
  loader: { type: Object, required: true },
  detail: { type: Object, default: null },
});

const artifact = ref(null);
const error = ref("");
const loading = ref(false);
const downloading = ref(false);
const downloadProgress = ref(null);
const downloadStatus = ref("");
const downloadController = ref(null);
const selectedID = ref("");
const artifactList = computed(() => props.detail?.artifacts || []);
const ids = computed(() => artifactIDs(props.detail));
const metadata = computed(() => artifact.value?.artifact || artifactList.value.find((item) => item.id === selectedID.value) || {});
const selectedProvenance = computed(() => (props.detail?.observations || []).filter((item) => item.artifactId === selectedID.value));
const evidenceStages = computed(() => artifactEvidenceStages(props.detail, selectedID.value));
const text = computed(() => artifactText(artifact.value?.content));

async function load() {
  const id = selectedID.value;
	artifact.value = null;
	error.value = "";
	downloadProgress.value = null;
	downloadStatus.value = "";
  if (!id) return;
  loading.value = true;
  try {
    const result = await props.loader.open(id);
    if (selectedID.value === id) artifact.value = result;
  } catch (cause) {
    if (selectedID.value === id) error.value = cause instanceof Error ? cause.message : "读取原始数据失败";
  } finally {
    if (selectedID.value === id) loading.value = false;
  }
}

async function copyCurrent() {
	if (!text.value || !navigator.clipboard?.writeText) return;
	await navigator.clipboard.writeText(text.value);
}

async function downloadCurrent() {
	const id = selectedID.value;
	if (!id || downloading.value) return;
	downloadStatus.value = "";
	downloadProgress.value = { current: 0, total: artifact.value?.totalBytes || 0 };
	const controller = new AbortController();
	downloadController.value = controller;
	downloading.value = true;
	try {
		const complete = await props.loader.download(id, { signal: controller.signal, onProgress: (current, total) => { downloadProgress.value = { current, total }; } });
		if (selectedID.value !== id || !complete) return;
		saveArtifact(complete, metadata.value, id, props.requestId);
		downloadStatus.value = `已保存完整文件（${complete.totalBytes} B）`;
	} catch (cause) {
		if (selectedID.value === id) error.value = cause instanceof Error ? cause.message : "下载原始数据失败";
	} finally {
		if (downloadController.value === controller) downloadController.value = null;
		downloading.value = false;
	}
}

function cancelDownload() { downloadController.value?.abort(); }

function saveArtifact(complete, fallback, id, requestID) {
	const metadata = complete.artifact || fallback;
	const file = new Blob(complete.parts, { type: metadata.mediaType || "application/octet-stream" });
	const link = document.createElement("a");
	link.href = URL.createObjectURL(file);
	link.download = metadata.filename || `${id || requestID}.artifact`;
	document.body.append(link);
  link.click();
  setTimeout(() => {
    link.remove();
    URL.revokeObjectURL(link.href);
  }, 0);
}

watch(ids, (next) => { if (!next.includes(selectedID.value)) selectedID.value = next[0] || ""; }, { immediate: true });
watch(selectedID, load, { immediate: true });
onUnmounted(() => { downloadController.value?.abort(); props.loader.clearAll?.(); });
</script>

<template>
  <section class="border border-edge-strong bg-surface shadow-print">
    <div class="flex flex-wrap items-start justify-between gap-3 border-b border-edge-soft px-4 py-3">
      <div><h2 class="text-[14px] font-bold text-ink">原始数据</h2><p class="mt-1 text-[11px] text-ink-faint">只在此标签被激活后读取本地 artifact；不会预取。</p></div>
      <div class="flex gap-2"><Button :disabled="!artifact || downloading" @click="copyCurrent">复制当前预览</Button><Button v-if="downloading" @click="cancelDownload">取消下载</Button><Button :disabled="!artifact || downloading" @click="downloadCurrent">{{ downloading ? "下载中..." : "下载完整文件" }}</Button></div>
    </div>
    <div v-if="artifactList.length" role="tablist" aria-label="原始证据 artifact" class="flex overflow-x-auto border-b border-edge-soft bg-surface-base">
      <button v-for="item in artifactList" :id="`artifact-tab-${item.id}`" :key="item.id" type="button" role="tab" :aria-selected="selectedID === item.id" :aria-controls="`artifact-panel-${item.id}`" class="shrink-0 border-r border-edge-soft px-3 py-2 text-left text-[11px] font-num last:border-r-0" :class="selectedID === item.id ? 'bg-brand text-brand-on' : 'text-ink-mute hover:text-ink'" @click="selectedID = item.id">{{ item.filename || item.id }}</button>
    </div>
    <div v-if="loading" class="px-4 py-6 text-[12px] text-ink-mute">读取本地 artifact...</div>
    <div v-else-if="error" class="px-4 py-6 text-[12px] text-danger-soft">{{ error }}</div>
    <div v-else-if="artifact" :id="`artifact-panel-${selectedID}`" role="tabpanel" :aria-labelledby="`artifact-tab-${selectedID}`">
      <dl class="grid grid-cols-1 divide-y divide-edge-soft border-b border-edge-soft text-[11.5px] sm:grid-cols-3 sm:divide-x sm:divide-y-0">
        <div class="px-4 py-3"><dt class="text-ink-faint">来源</dt><dd class="mt-1 font-num text-ink">{{ metadata.sourceId || "—" }}</dd></div>
        <div class="px-4 py-3"><dt class="text-ink-faint">类型 / 大小</dt><dd class="mt-1 font-num text-ink">{{ metadata.mediaType || "—" }} / {{ metadata.sizeBytes ?? "—" }} B</dd></div>
        <div class="px-4 py-3"><dt class="text-ink-faint">采集等级</dt><dd class="mt-1 font-num text-ink">{{ metadata.captureLevel || "—" }}</dd></div>
        <div class="px-4 py-3"><dt class="text-ink-faint">读取偏移</dt><dd class="mt-1 font-num text-ink">{{ artifact.offset ?? 0 }} B</dd></div>
        <div class="px-4 py-3"><dt class="text-ink-faint">原始总长度</dt><dd class="mt-1 font-num text-ink">{{ artifact.totalBytes ?? metadata.sizeBytes ?? "—" }} B</dd></div>
        <div class="px-4 py-3"><dt class="text-ink-faint">读取状态</dt><dd class="mt-1 font-num text-ink">{{ artifact.truncated ? "已截断" : "完整" }}</dd></div>
      </dl>
      <p v-if="artifact.truncated" class="border-b border-warn-edge bg-warn-tint px-4 py-3 text-[11.5px] text-warn">当前仅渲染从 {{ artifact.offset ?? 0 }} B 开始的预览；下载会按页读取并保存完整 artifact。</p>
      <p v-if="downloadProgress" class="border-b border-edge-soft px-4 py-3 text-[11.5px] text-ink-mute">下载进度：{{ downloadProgress.current }} / {{ downloadProgress.total }} B</p>
      <p v-if="downloadStatus" class="border-b border-success-edge bg-success-tint px-4 py-3 text-[11.5px] text-success">{{ downloadStatus }}</p>
      <div class="border-b border-edge-soft px-4 py-3 text-[11.5px]"><span class="text-ink-faint">Provenance（Relay / OTel / transcript）</span><span class="ml-2 font-num text-ink">{{ selectedProvenance.map((item) => `${item.sourceId}:${item.kind}`).join(" · ") || `${metadata.sourceId || "—"}:artifact` }}</span></div>
      <div class="grid grid-cols-1 divide-y divide-edge-soft border-b border-edge-soft sm:grid-cols-2 sm:divide-x sm:divide-y-0">
        <div v-for="stage in evidenceStages" :key="stage.key" class="px-4 py-3 text-[11.5px]"><div class="font-semibold text-ink">{{ stage.label }}</div><div class="mt-1 flex flex-wrap gap-x-3 gap-y-1 font-num"><span v-for="(state, field) in stage.fields" :key="field" :class="state === 'captured' ? 'text-ink' : 'text-ink-faint'">{{ field }}: {{ state === "captured" ? "已捕获" : "unknown" }}</span></div></div>
      </div>
      <pre class="max-h-[420px] overflow-auto whitespace-pre-wrap break-words bg-surface-base px-4 py-4 font-num text-[11px] leading-5 text-ink">{{ text || "（二进制或空 artifact）" }}</pre>
    </div>
    <p v-else class="px-4 py-6 text-[12px] text-ink-mute">没有可读取的原始 artifact。</p>
  </section>
</template>
