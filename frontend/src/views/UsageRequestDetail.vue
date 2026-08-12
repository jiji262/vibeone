<script setup>
import Button from "@/components/ui/Button.vue";
import RequestConversation from "@/components/usage/RequestConversation.vue";
import RequestCost from "@/components/usage/RequestCost.vue";
import RequestOverview from "@/components/usage/RequestOverview.vue";
import RequestRaw from "@/components/usage/RequestRaw.vue";
import RequestStream from "@/components/usage/RequestStream.vue";
import RequestTools from "@/components/usage/RequestTools.vue";
import { createArtifactLoader } from "@/components/usage/requestArtifacts";
import { usageApi } from "@/services/usageApi";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const props = defineProps({ id: { type: String, default: "" }, route: { type: Object, default: null } });
const currentRoute = useRoute();
const router = useRouter();
const requestID = computed(() => props.id || props.route?.params?.id || currentRoute.params.id || "");
const detail = ref(null);
const loading = ref(false);
const error = ref("");
const activeTab = ref("overview");
const artifactLoader = createArtifactLoader(usageApi.artifact);
const tabs = [
  ["overview", "概览"], ["conversation", "对话"], ["tools", "工具"],
  ["stream", "流事件"], ["raw", "原始数据"], ["cost", "费用"],
];

async function loadDetail() {
  const id = requestID.value;
  detail.value = null;
  error.value = "";
  if (!id) { error.value = "缺少请求 ID"; return; }
  loading.value = true;
  try {
    const result = await usageApi.request(id);
    if (requestID.value === id) detail.value = result;
  } catch (cause) {
    if (requestID.value === id) error.value = cause instanceof Error ? cause.message : "读取请求详情失败";
  } finally {
    if (requestID.value === id) loading.value = false;
  }
}

watch(requestID, loadDetail, { immediate: true });
</script>

<template>
  <main class="mx-auto flex min-h-0 flex-1 w-full max-w-[1080px] flex-col gap-4 overflow-y-auto px-5 py-5">
    <header class="flex flex-wrap items-start justify-between gap-3 border border-edge-strong bg-surface px-4 py-3 shadow-print">
      <div><p class="font-num text-[10px] font-semibold tracking-[0.16em] text-ink-faint">USAGE / REQUEST</p><h1 class="mt-1 text-[17px] font-bold text-ink">请求详情</h1><p class="mt-1 font-num text-[11px] text-ink-mute">{{ requestID }}</p></div>
      <Button @click="router.push('/usage')">返回请求列表</Button>
    </header>

    <div role="tablist" aria-label="请求详情标签" class="flex overflow-x-auto border border-edge-strong bg-surface">
      <button v-for="[key, label] in tabs" :id="`request-tab-${key}`" :key="key" type="button" role="tab" :aria-selected="activeTab === key" :aria-controls="`request-panel-${key}`" class="shrink-0 border-r border-edge-soft px-3 py-2.5 text-[12px] font-semibold transition-colors last:border-r-0" :class="activeTab === key ? 'bg-brand text-brand-on' : 'text-ink-mute hover:bg-surface-base hover:text-ink'" @click="activeTab = key">{{ label }}</button>
    </div>

    <section v-if="loading" class="border border-edge-strong bg-surface px-4 py-8 text-[12px] text-ink-mute">读取请求摘要...</section>
    <section v-else-if="error" class="border border-danger-edge bg-danger-tint px-4 py-5 text-[12px] text-danger-soft"><p>{{ error }}</p><button type="button" class="mt-3 border border-danger-edge px-3 py-1.5 font-semibold" @click="loadDetail">重试</button></section>
    <section v-else-if="detail" :id="`request-panel-${activeTab}`" role="tabpanel" :aria-labelledby="`request-tab-${activeTab}`">
      <RequestOverview v-if="activeTab === 'overview'" :detail="detail" />
      <RequestConversation v-else-if="activeTab === 'conversation'" :detail="detail" />
      <RequestTools v-else-if="activeTab === 'tools'" :detail="detail" />
      <RequestStream v-else-if="activeTab === 'stream'" :detail="detail" />
      <RequestRaw v-else-if="activeTab === 'raw'" :key="requestID" :request-id="requestID" :loader="artifactLoader" :detail="detail" />
      <RequestCost v-else-if="activeTab === 'cost'" :detail="detail" />
    </section>
  </main>
</template>
