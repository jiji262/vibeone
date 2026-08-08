<script setup>
import LocalAccountCard from "@/components/providers/LocalAccountCard.vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { showModal } from "@/composables/useModal";
import {
  appState,
  buildModelAdapterTestRequestHash,
  deleteProviderAt,
  duplicateProviderAt,
  flattenProvidersToModelAdapters,
  getModelAdapterTestResult,
  refreshModelAdapterTestResults,
  reloadUserConfig,
  runModelAdapterTest,
} from "@/state/appState";
import { computed, onMounted, ref, watch } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

const typeTabs = [
  { label: "全部", value: "all" },
  { label: "OpenAI 兼容", value: "openai", icon: "icon-[bxl--openai]" },
  { label: "Anthropic", value: "anthropic", icon: "icon-[logos--claude-icon]" },
];

const activeType = ref("all");
const localAccountState = ref("not-logged-in");
const batchTesting = ref(false);
const batchCompleted = ref(0);
const batchTotal = ref(0);
// providerBatch 记录"单个 Provider 测试"的独立进度，避免与"测试全部"共用计数导致卡片显示全局数字。
const providerBatch = ref(null);
const activeAdapterTests = ref({});

function providerKey(provider) {
  return provider.id || `${provider.baseURL}-${provider.displayName}`;
}

function providerBatchProgress(provider) {
  const batch = providerBatch.value;
  if (!batch || batch.key !== providerKey(provider)) return null;
  return `${batch.completed}/${batch.total}`;
}

const typeSegments = computed(() =>
  typeTabs.map((tab) => ({
    ...tab,
    badge: tab.value === "all"
      ? appState.providers.length
      : appState.providers.filter((provider) => provider.type === tab.value).length,
  })),
);

const filteredProviders = computed(() =>
  activeType.value === "all"
    ? appState.providers
    : appState.providers.filter((provider) => provider.type === activeType.value),
);
const anyAdapterTesting = computed(() => Object.keys(activeAdapterTests.value).length > 0);

watch(
  () => appState.providers,
  (providers) => {
    if (activeType.value === "all") return;
    if (providers.some((provider) => provider.type === activeType.value)) return;
    activeType.value = "all";
  },
  { deep: true, immediate: true },
);

function providerAdapters(provider) {
  return flattenProvidersToModelAdapters([provider]);
}

function adapterTestKey(adapter) {
  return `${buildModelAdapterTestRequestHash(adapter)}\n${adapter.displayName || adapter.modelID}`;
}

function isAdapterTestActive(adapter) {
  return Boolean(activeAdapterTests.value[adapterTestKey(adapter)]);
}

function setAdapterTestActive(adapter, active) {
  const key = adapterTestKey(adapter);
  const next = { ...activeAdapterTests.value };
  if (active) {
    next[key] = true;
  } else {
    delete next[key];
  }
  activeAdapterTests.value = next;
}

function isProviderTesting(provider) {
  return providerAdapters(provider).some((adapter) => isAdapterTestActive(adapter));
}

function providerTestRows(provider) {
  return providerAdapters(provider).map((adapter) => ({
    adapter,
    result: getModelAdapterTestResult(adapter),
    running: isAdapterTestActive(adapter),
  }));
}

function providerHasTestResults(provider) {
  return providerTestRows(provider).some((row) => modelTestStatus(row) !== "idle");
}

function modelTestStatus(row) {
  if (row.running || row.result?.status === "running") return "running";
  return row.result?.status || "idle";
}

function modelTestSummary(row) {
  const status = modelTestStatus(row);
  if (status === "running") return "测试中...";
  if (status === "success") return row.result?.summaryText || "测试通过";
  if (status === "error") return row.result?.error || row.result?.summaryText || "测试失败";
  return "尚未测试";
}

function modelTestDetail(row) {
  const error = String(row.result?.error || "").trim();
  const raw = String(row.result?.rawResponse || "").trim();
  if (error && raw && raw !== error) return `${error}\n\n${raw}`;
  return raw || error || "上游没有返回更多错误详情。";
}

function modelTestStatusClass(row) {
  switch (modelTestStatus(row)) {
    case "success":
      return "border-ok-edge bg-ok-tint text-ok";
    case "error":
      return "border-danger-edge bg-danger-tint text-danger-soft";
    case "running":
      return "border-warn-edge bg-warn-tint text-warn";
    default:
      return "border-edge bg-surface-base text-ink-mute";
  }
}

// 状态脊线：全部通过 → 绿；有失败 → 红；其余 → 灰。
function providerSpineClass(provider) {
  const rows = providerTestRows(provider);
  if (rows.length === 0) return "bg-edge-strong";
  let success = 0;
  for (const row of rows) {
    const status = modelTestStatus(row);
    if (status === "error") return "bg-danger";
    if (status === "success") success += 1;
  }
  if (success === rows.length) return "bg-ok";
  return "bg-edge-strong";
}

function enabledModels(provider) {
  return provider.models.filter((model) => model.enabled);
}

function providerTestSummary(provider) {
  const adapters = providerAdapters(provider);
  if (adapters.length === 0) {
    return "未选择模型";
  }
  let success = 0;
  let running = 0;
  let failed = 0;
  for (const adapter of adapters) {
    const result = getModelAdapterTestResult(adapter);
    if (result?.status === "success") success += 1;
    if (isAdapterTestActive(adapter) || result?.status === "running") running += 1;
    if (result?.status === "error") failed += 1;
  }
  if (running > 0) return `测试中 ${running}/${adapters.length}`;
  if (failed > 0) return `${success} 成功 · ${failed} 失败`;
  if (success > 0) return `${success}/${adapters.length} 已通过`;
  return "尚未测试";
}

function providerTestSummaryClass(provider) {
  const summary = providerTestSummary(provider);
  if (summary.includes("失败")) return "text-danger-soft";
  if (summary.includes("已通过")) return "text-ok";
  return "text-ink-faint";
}

function maskSecret(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  if (text.length <= 8) return `${"*".repeat(Math.max(text.length - 2, 0))}${text.slice(-2)}`;
  return `${text.slice(0, 4)}****${text.slice(-4)}`;
}

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

function formatIndex(index) {
  return String(index + 1).padStart(2, "0");
}

async function showActionError(title, error) {
  await showModal({
    title,
    content: String(error || "服务错误").trim() || "服务错误",
    showCancel: false,
  });
}

function openEditor(index = -1) {
  router.push({
    path: "/model-editor",
    query: {
      index: String(index),
      type: activeType.value === "all" ? "openai" : activeType.value,
    },
  });
}

async function handleDeleteProvider(provider) {
  const index = appState.providers.indexOf(provider);
  if (index < 0) return;
  const confirmed = await showModal({
    title: "删除 Provider",
    content: `将删除 ${provider.displayName} 以及其中 ${enabledModels(provider).length} 个已启用模型。此操作会同步移除 Cursor 模型列表中的对应条目。`,
    confirmText: "删除",
  });
  if (!confirmed) return;
  const result = await deleteProviderAt(index);
  if (!result.ok) {
    await showActionError("删除失败", result.error);
  }
}

async function handleDuplicateProvider(provider) {
  const index = appState.providers.indexOf(provider);
  if (index < 0) return;
  const result = await duplicateProviderAt(index);
  if (!result.ok) {
    await showActionError("复制失败", result.error);
  }
}

async function executeAdapterTest(adapter) {
  setAdapterTestActive(adapter, true);
  try {
    await runModelAdapterTest(adapter);
  } catch (_error) {
    // The backend stores and broadcasts the structured failure result.
  } finally {
    setAdapterTestActive(adapter, false);
  }
}

async function handleTestProvider(provider) {
  const adapters = providerAdapters(provider);
  if (adapters.length === 0 || anyAdapterTesting.value) return;
  const key = providerKey(provider);
  providerBatch.value = { key, completed: 0, total: adapters.length };
  try {
    const queue = adapters.slice();
    const workers = Array.from({ length: Math.min(6, queue.length) }, async () => {
      while (queue.length > 0) {
        const adapter = queue.shift();
        if (!adapter) return;
        await executeAdapterTest(adapter);
        if (providerBatch.value?.key === key) {
          providerBatch.value = {
            ...providerBatch.value,
            completed: providerBatch.value.completed + 1,
          };
        }
      }
    });
    await Promise.all(workers);
    await refreshModelAdapterTestResults().catch(() => {});
  } finally {
    providerBatch.value = null;
  }
}

async function handleTestAll() {
  const adapters = filteredProviders.value.flatMap((provider) => providerAdapters(provider));
  if (adapters.length === 0 || batchTesting.value || anyAdapterTesting.value) return;
  batchTesting.value = true;
  batchCompleted.value = 0;
  batchTotal.value = adapters.length;
  try {
    const queue = adapters.slice();
    const workers = Array.from({ length: Math.min(10, queue.length) }, async () => {
      while (queue.length > 0) {
        const adapter = queue.shift();
        if (!adapter) return;
        await executeAdapterTest(adapter);
        batchCompleted.value += 1;
      }
    });
    await Promise.all(workers);
    await refreshModelAdapterTestResults().catch(() => {});
  } finally {
    batchTesting.value = false;
  }
}

onMounted(async () => {
  await reloadUserConfig({ modelAdaptersOnly: true }).catch(() => {});
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[920px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">PROVIDERS</div>
          <h1 class="mt-1.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">模型接入</h1>
          <p class="mt-1 text-[12.5px] text-ink-mute">一份连接信息，接入多个模型渠道；勾选的模型会自动进入 Cursor 模型列表。</p>
        </div>
        <Button variant="primary" :disabled="appState.configSaving || batchTesting" @click="openEditor()">
          + 新增 Provider
        </Button>
      </div>

      <!-- 本机账号置顶卡片:独立于 Provider v-for(spec §6.1),状态回传供空态判定 -->
      <LocalAccountCard @state="(state) => (localAccountState = state)" />

      <!-- 工具行 -->
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <SegmentedControl v-model="activeType" :options="typeSegments" aria-label="Provider 类型" />
        <Button
          variant="default"
          :disabled="batchTesting || anyAdapterTesting || filteredProviders.length === 0"
          @click="handleTestAll"
        >
          <span class="icon-[mdi--flash] text-[14px] text-warn"></span>
          {{ batchTesting ? `测试中 ${batchCompleted}/${batchTotal}` : "测试全部" }}
        </Button>
      </div>

      <!-- 空态 -->
      <div
        v-if="filteredProviders.length === 0 && localAccountState !== 'ok' && localAccountState !== 'enabled' && localAccountState !== 'enabled-invalid'"
        class="flex min-h-[300px] flex-col items-center justify-center border border-dashed border-edge-strong bg-surface px-6 text-center"
      >
        <div class="flex size-12 items-center justify-center border border-brand-edge bg-brand-tint text-brand">
          <span class="icon-[mdi--server-plus] text-2xl"></span>
        </div>
        <div class="mt-4 text-[15px] font-bold text-white">还没有 Provider</div>
        <div class="mt-1 max-w-[420px] text-[12.5px] leading-6 text-ink-mute">添加连接信息后，可以直接拉取模型并批量选择，不再逐个重复填写 URL 和 API Key。</div>
        <Button class="mt-5" variant="primary" @click="openEditor()">添加第一个 Provider</Button>
      </div>

      <!-- Provider 行列表 -->
      <div v-else class="flex flex-col gap-3">
        <div
          v-for="(provider, listIndex) in filteredProviders"
          :key="providerKey(provider)"
          class="relative border border-edge-strong bg-surface pb-4 pl-[28px] pr-6 pt-[15px] shadow-print transition-colors"
        >
          <div class="absolute bottom-0 left-0 top-0 w-[3px]" :class="providerSpineClass(provider)"></div>

          <div class="v-prow flex items-center gap-[13px]">
            <span class="font-num text-[9px] font-bold tracking-[0.1em] text-ink-faint">{{ formatIndex(listIndex) }}</span>
            <div class="grid size-[34px] shrink-0 place-items-center border border-edge bg-surface-base">
              <span :class="provider.type === 'anthropic' ? 'icon-[logos--claude-icon]' : 'icon-[bxl--openai]'" class="text-[16px]"></span>
            </div>
            <div class="min-w-0 flex-1">
              <div class="truncate text-[14px] font-bold" :title="provider.displayName">{{ provider.displayName }}</div>
              <div class="mt-px truncate font-num text-[10.5px] text-ink-faint" :title="provider.baseURL">{{ formatHost(provider.baseURL) }}</div>
            </div>
            <div class="v-pmeta ml-auto flex shrink-0 items-center gap-4">
              <span class="whitespace-nowrap font-num text-[10.5px] text-ink-faint">{{ provider.credentialSource === "local-codex" ? "本机账号" : maskSecret(provider.apiKey) }}</span>
              <span class="whitespace-nowrap font-num text-[10.5px] font-bold tracking-[0.06em]" :class="providerTestSummaryClass(provider)">
                {{ isProviderTesting(provider) && providerBatchProgress(provider) ? `测试中 ${providerBatchProgress(provider)}` : providerTestSummary(provider) }}
              </span>
              <div class="flex gap-[3px]">
                <button
                  type="button"
                  class="grid size-[27px] place-items-center border border-edge text-ink-faint transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
                  title="测试该 Provider 全部模型"
                  :disabled="batchTesting || anyAdapterTesting"
                  @click="handleTestProvider(provider)"
                >
                  <span v-if="isProviderTesting(provider)" class="icon-[mdi--loading] animate-spin text-[12px]"></span>
                  <span v-else class="icon-[mdi--flash] text-[12px]"></span>
                </button>
                <button
                  type="button"
                  class="grid size-[27px] place-items-center border border-edge text-ink-faint transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
                  title="管理模型"
                  :disabled="appState.configSaving"
                  @click="openEditor(appState.providers.indexOf(provider))"
                >
                  <span class="icon-[mdi--pencil-outline] text-[12px]"></span>
                </button>
                <button
                  type="button"
                  class="grid size-[27px] place-items-center border border-edge text-ink-faint transition-colors hover:border-edge-ink hover:text-ink disabled:opacity-45"
                  title="复制 Provider"
                  :disabled="appState.configSaving || batchTesting"
                  @click="handleDuplicateProvider(provider)"
                >
                  <span class="icon-[mdi--content-copy] text-[12px]"></span>
                </button>
                <button
                  type="button"
                  class="grid size-[27px] place-items-center border border-edge text-ink-faint transition-colors hover:border-danger-edge hover:bg-danger-tint hover:text-danger disabled:opacity-45"
                  title="删除 Provider"
                  :disabled="appState.configSaving"
                  @click="handleDeleteProvider(provider)"
                >
                  <span class="icon-[mdi--close] text-[12px]"></span>
                </button>
              </div>
            </div>
          </div>

          <div class="mt-2.5 flex flex-wrap gap-1.5 pl-[47px]">
            <span
              v-for="model in enabledModels(provider).slice(0, 8)"
              :key="model.id || model.modelID"
              class="max-w-[200px] truncate border border-edge-soft bg-surface-base px-2 py-[3px] font-num text-[10px] text-ink-mute"
              :title="model.modelID"
            >
              {{ model.displayName || model.modelID }}
            </span>
            <span v-if="enabledModels(provider).length > 8" class="border border-dashed border-edge-soft px-2 py-[3px] font-num text-[10px] text-ink-faint">
              +{{ enabledModels(provider).length - 8 }}
            </span>
            <span v-if="enabledModels(provider).length === 0" class="py-[3px] text-[11px] text-ink-faint">未选择模型</span>
          </div>

          <!-- 测试结果明细 -->
          <div v-if="providerHasTestResults(provider)" class="ml-[47px] mt-3 space-y-1.5 border border-edge bg-surface-base p-2">
            <div
              v-for="row in providerTestRows(provider)"
              :key="adapterTestKey(row.adapter)"
              class="border px-2.5 py-2"
              :class="modelTestStatusClass(row)"
            >
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0">
                  <div class="truncate text-xs font-semibold" :title="row.adapter.modelID">
                    {{ row.adapter.displayName || row.adapter.modelID }}
                  </div>
                  <div class="mt-0.5 break-words text-[11px] opacity-85">
                    {{ modelTestSummary(row) }}
                  </div>
                </div>
                <span v-if="modelTestStatus(row) === 'running'" class="icon-[mdi--loading] mt-0.5 shrink-0 animate-spin text-sm"></span>
                <span v-else-if="modelTestStatus(row) === 'success'" class="icon-[mdi--check-circle] mt-0.5 shrink-0 text-sm"></span>
                <span v-else-if="modelTestStatus(row) === 'error'" class="icon-[mdi--alert-circle] mt-0.5 shrink-0 text-sm"></span>
              </div>
              <details v-if="modelTestStatus(row) === 'error'" class="mt-2 border-t border-edge pt-1.5">
                <summary class="cursor-pointer select-none text-[11px] font-semibold">错误详情</summary>
                <pre class="mt-1.5 max-h-40 overflow-auto whitespace-pre-wrap break-all bg-surface p-2 font-num text-[10px] leading-4 text-danger-soft">{{ modelTestDetail(row) }}</pre>
              </details>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 窄宽：名称与 key/状态/操作分行（与设计稿 v6.1 断点一致） */
@media (max-width: 900px) {
  .v-prow {
    flex-wrap: wrap;
    row-gap: 8px;
  }
  .v-pmeta {
    margin-left: 47px;
    width: 100%;
    justify-content: flex-start;
  }
}
</style>
