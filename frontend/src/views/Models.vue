<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import modelsArt from "@/assets/illustrations/models.png";
import LocalAccountCard from "@/components/providers/LocalAccountCard.vue";
import ModelEndpointFallback from "@/components/providers/ModelEndpointFallback.vue";
import ModelTestCostConfirm from "@/components/providers/ModelTestCostConfirm.vue";
import ModelTestFreshness from "@/components/providers/ModelTestFreshness.vue";
import ProviderDrawer from "@/components/providers/ProviderDrawer.vue";
import { showModal } from "@/composables/useModal";
import { useModelCapabilities } from "@/composables/useModelCapabilities";
import {
  appState,
  buildModelAdapterTestRequestHash,
  deleteProviderAt,
  flattenProvidersToModelAdapters,
  formatDuration,
  refreshModelAdapterTestResults,
  reloadUserConfig,
  runModelAdapterTest,
} from "@/state/appState";
import {
  buildModelAdapterTestViewKey,
  buildProviderModelTestViews,
} from "@/state/modelTestViews";
import { contextLabel } from "@/state/modelCapabilities";
import { modelTestCostStorage, needsModelTestCostConfirm } from "@/state/modelTestCost";
import { drawerTypeFromQuery } from "@/state/providerRoute";
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const typeTabs = [
  { label: "全部", value: "all" },
  { label: "OpenAI 兼容", value: "openai" },
  { label: "Anthropic 协议", value: "anthropic" },
];

const activeType = ref("all");
const searchQuery = ref("");
const expandedProviderKey = ref("");
const localAccountState = ref("not-logged-in");
const batchTesting = ref(false);
const batchCompleted = ref(0);
const batchTotal = ref(0);
const activeAdapterTests = ref({});
const expandedErrorKeys = ref({});
// 批量测速前的费用确认框（C20）；未达阈值或已选「不再提示」时不弹、也不多出 await。
const costConfirm = ref(null);
const drawerVisible = ref(false);
// 从账号卡片打开时，在草稿初始化后获取一次；普通编辑不自动联网。
const drawerDiscoverOnOpen = ref(false);
const drawerIndex = ref(-1);
// 复制渠道时的源下标，只在这一次打开期间生效；抽屉保存时按新增追加。
const drawerCloneFrom = ref(-1);
// 从接管页跳来时由 query.type 指定新增抽屉的协议，只在这一次打开期间生效。
const drawerTypeOverride = ref("");
const drawerDefaultType = computed(() =>
  drawerTypeOverride.value || (activeType.value === "all" ? "openai" : activeType.value));

const typeSegments = computed(() =>
  typeTabs.map((tab) => ({
    ...tab,
    badge: tab.value === "all"
      ? appState.providers.length
      : appState.providers.filter((provider) => provider.type === tab.value).length,
  })),
);

const filteredProviders = computed(() => {
  const query = searchQuery.value.trim().toLowerCase();
  return appState.providers.filter((provider) => {
    if (activeType.value !== "all" && provider.type !== activeType.value) return false;
    if (!query) return true;
    if (provider.displayName.toLowerCase().includes(query)) return true;
    if (String(provider.baseURL).toLowerCase().includes(query)) return true;
    return provider.models.some((model) => model.modelID.toLowerCase().includes(query));
  });
});

const anyAdapterTesting = computed(() => Object.keys(activeAdapterTests.value).length > 0);
const showEmptyState = computed(() =>
  appState.providers.length === 0 && !["ok", "enabled", "enabled-invalid"].includes(localAccountState.value));

watch(
  () => appState.providers,
  (providers) => {
    if (activeType.value === "all") return;
    if (providers.some((provider) => provider.type === activeType.value)) return;
    activeType.value = "all";
  },
  { deep: true },
);

function providerKey(provider) {
  return provider.id || `${provider.baseURL}-${provider.displayName}`;
}

function providerResultsID(provider) {
  return `provider-test-results-${encodeURIComponent(providerKey(provider))}`;
}

function errorDetailID(row) {
  const modelID = encodeURIComponent(row.adapter.modelID);
  return `model-test-error-${modelID}-${buildModelAdapterTestRequestHash(row.adapter)}`;
}

// 只写协议名,不放厂商 logo:中转站也走这两种协议,logo 会暗示官方关联。
function protocolLabel(provider) {
  return provider.type === "anthropic" ? "Anthropic 协议" : "OpenAI 兼容";
}

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "本机账号";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

function maskSecret(value) {
  const text = String(value || "").trim();
  if (!text) return "";
  if (text.length <= 8) return `${"*".repeat(Math.max(text.length - 2, 0))}${text.slice(-2)}`;
  return `${text.slice(0, 4)}****${text.slice(-4)}`;
}

function providerSubtitle(provider) {
  const key = provider.credentialSource === "local-codex" ? "本机 Codex 登录" : maskSecret(provider.apiKey);
  return key ? `${formatHost(provider.baseURL)} · ${key}` : formatHost(provider.baseURL);
}

function enabledModels(provider) {
  return provider.models.filter((model) => model.enabled);
}

function adapterTestKey(adapter) {
  return buildModelAdapterTestViewKey(adapter, buildModelAdapterTestRequestHash(adapter));
}

function setAdapterTestActive(adapter, active) {
  const next = { ...activeAdapterTests.value };
  const key = adapterTestKey(adapter);
  if (active) next[key] = true;
  else delete next[key];
  activeAdapterTests.value = next;
}

const EMPTY_PROVIDER_TEST_VIEW = Object.freeze({
  rows: Object.freeze([]),
  orderedRows: Object.freeze([]),
  failedRows: Object.freeze([]),
  total: 0,
  running: 0,
  failed: 0,
  passed: 0,
  idle: 0,
});

const providerTestViews = computed(() => new Map(
  buildProviderModelTestViews(appState.providers, {
    toAdapters: (provider) => flattenProvidersToModelAdapters([provider]),
    getRequestHash: buildModelAdapterTestRequestHash,
    testResults: appState.modelAdapterTestResults,
    activeTests: activeAdapterTests.value,
  }).map((view) => [view.providerKey, view]),
));

function providerTestView(provider) {
  return providerTestViews.value.get(providerKey(provider)) || EMPTY_PROVIDER_TEST_VIEW;
}

function providerStatus(provider) {
  const stats = providerTestView(provider);
  if (stats.total === 0) return { tone: "neutral", text: "未选择模型" };
  if (stats.running > 0) return { tone: "warn", text: `测试中 ${stats.total - stats.running}/${stats.total}` };
  if (stats.failed > 0) return { tone: "danger", text: `${stats.passed} 通过 · ${stats.failed} 失败` };
  if (stats.passed === stats.total) return { tone: "accent", text: `${stats.passed}/${stats.total} 通过` };
  if (stats.passed > 0) return { tone: "accent", text: `${stats.passed}/${stats.total} 通过` };
  return { tone: "neutral", text: "尚未测试" };
}

// 参数行里留空的上下文显示 Cursor 路径的自动值；拿不到时仍是「默认」。
const { limitsFor } = useModelCapabilities(() => appState.providers.flatMap((provider) =>
  enabledModels(provider).map((model) => ({ type: provider.type, modelID: model.modelID }))));

function modelParamsText(adapter) {
  const effort = adapter.type === "anthropic" ? adapter.anthropicThinkingEffort : adapter.reasoningEffort;
  const effortLabels = { low: "低", medium: "中", high: "高", xhigh: "极高", max: "最高" };
  const context = contextLabel(adapter.contextWindowTokens, limitsFor(adapter.type, adapter.modelID));
  return `思考强度 ${effortLabels[effort] || "中"} · 上下文 ${context}`;
}

function modelErrorDetail(row) {
  const error = String(row.result?.error || "").trim();
  const raw = String(row.result?.rawResponse || "").trim();
  if (raw && error && raw !== error) return `${error}\n\n${raw}`;
  return raw || error || "上游没有返回更多错误详情。";
}

function compactErrorText(value) {
  return String(value || "")
    .replace(/\s+/g, " ")
    .replace(/^(?:测试失败|model test failed)\s*[·:：-]?\s*/i, "")
    .trim();
}

function modelErrorSummary(row) {
  const error = compactErrorText(row.result?.error);
  if (!error) return "上游没有返回可读的失败原因";
  return error.length > 220 ? `${error.slice(0, 219)}…` : error;
}

function modelErrorMeta(row) {
  const detail = modelErrorDetail(row);
  const httpStatus = detail.match(/(?:HTTP\s*|status["'\s:=]+)(\d{3})/i)?.[1] || "";
  const code = detail.match(/["']?(?:code|type)["']?\s*[:=]\s*["']([a-z0-9_.-]+)["']/i)?.[1] || "";
  return [
    httpStatus ? `HTTP ${httpStatus}` : "",
    code && code !== httpStatus ? code : "",
  ].filter(Boolean);
}

function isErrorExpanded(row) {
  return Boolean(expandedErrorKeys.value[adapterTestKey(row.adapter)]);
}

function toggleErrorDetail(row) {
  const key = adapterTestKey(row.adapter);
  expandedErrorKeys.value = {
    ...expandedErrorKeys.value,
    [key]: !expandedErrorKeys.value[key],
  };
}

function resultStatusText(status) {
  return {
    error: "模型测试失败",
    running: "检测中",
    success: "检测通过",
    idle: "待检测",
  }[status] || "待检测";
}

function rowStatusIcon(status) {
  return {
    error: "icon-[mdi--alert-circle]",
    running: "icon-[mingcute--loading-fill] atr-spin",
    success: "icon-[mdi--check]",
    idle: "",
  }[status] || "";
}

function rowStatusClasses(status) {
  return {
    error: "border-danger-edge bg-danger-surface text-danger-ink",
    running: "border-hairline-strong bg-warn-tint text-warn-ink",
    success: "border-hairline bg-accent-tint text-accent-deepink",
    idle: "border-hairline bg-chip text-ink-3",
  }[status] || "border-hairline bg-chip text-ink-3";
}

function toggleProvider(provider) {
  const key = providerKey(provider);
  expandedProviderKey.value = expandedProviderKey.value === key ? "" : key;
}

function openDrawer(index, discoverOnOpen = false) {
  drawerIndex.value = index;
  drawerCloneFrom.value = -1;
  drawerDiscoverOnOpen.value = discoverOnOpen;
  drawerVisible.value = true;
}

// 复制只打开抽屉，不落盘；本机 Codex 账号只能有一个，模板里不给入口。
function openCloneDrawer(provider) {
  drawerIndex.value = -1;
  drawerCloneFrom.value = appState.providers.indexOf(provider);
  drawerDiscoverOnOpen.value = false;
  drawerVisible.value = true;
}

function closeDrawer() {
  drawerVisible.value = false;
  drawerDiscoverOnOpen.value = false;
  drawerTypeOverride.value = "";
  if (route.query.edit !== undefined) {
    router.replace({ path: "/models" });
  }
}

async function handleDeleteProvider(provider) {
  const index = appState.providers.indexOf(provider);
  if (index < 0) return;
  const confirmed = await showModal({
    title: `删除 ${provider.displayName}？`,
    content: `会一并移除其中 ${enabledModels(provider).length} 个已启用模型，正在用它的工具（Grok Build、Claude Code、Codex）会立刻失去这些模型。`,
    confirmText: "删除",
    danger: true,
  });
  if (!confirmed) return;
  const result = await deleteProviderAt(index);
  if (!result.ok) {
    await showModal({ title: "删除失败", content: result.error, showCancel: false });
  }
}

async function executeAdapterTest(adapter) {
  setAdapterTestActive(adapter, true);
  try {
    await runModelAdapterTest(adapter);
  } catch (_error) {
    // 失败结果由后端结构化存储并广播，这里不再重复处理。
  } finally {
    setAdapterTestActive(adapter, false);
  }
}

// track=false 用于单渠道 / 单模型测试：它们有各自的行内进度，不该动页头的总计数。
async function runTestQueue(adapters, concurrency, track = true) {
  const queue = adapters.slice();
  const workers = Array.from({ length: Math.min(concurrency, queue.length) }, async () => {
    while (queue.length > 0) {
      const adapter = queue.shift();
      if (!adapter) return;
      await executeAdapterTest(adapter);
      if (track) batchCompleted.value += 1;
    }
  });
  await Promise.all(workers);
  await refreshModelAdapterTestResults().catch(() => {});
}

async function handleTestAll() {
  const adapters = filteredProviders.value.flatMap((provider) => flattenProvidersToModelAdapters([provider]));
  if (adapters.length === 0 || batchTesting.value || anyAdapterTesting.value) return;
  if (needsModelTestCostConfirm(adapters.length, modelTestCostStorage())) {
    if (!(await costConfirm.value.confirm(adapters.length))) return;
    if (batchTesting.value || anyAdapterTesting.value) return;
  }
  batchTesting.value = true;
  batchCompleted.value = 0;
  batchTotal.value = adapters.length;
  try {
    await runTestQueue(adapters, 10);
  } finally {
    batchTesting.value = false;
  }
}

async function handleRetestOne(row) {
  if (row.running) return;
  await executeAdapterTest(row.adapter);
  await refreshModelAdapterTestResults().catch(() => {});
}

function isProviderTesting(provider) {
  return providerTestView(provider).running > 0;
}

// 单渠道测试：把这份 Base URL + Key 下的模型全跑一遍，用来判断这条渠道是否还有效。
async function handleTestProvider(provider) {
  const adapters = flattenProvidersToModelAdapters([provider]);
  if (adapters.length === 0 || batchTesting.value || isProviderTesting(provider)) return;
  if (needsModelTestCostConfirm(adapters.length, modelTestCostStorage())) {
    if (!(await costConfirm.value.confirm(adapters.length))) return;
    if (batchTesting.value || isProviderTesting(provider)) return;
  }
  await runTestQueue(adapters, 6, false);
}

onMounted(async () => {
  await reloadUserConfig({ modelAdaptersOnly: true }).catch(() => {});
  const edit = route.query.edit;
  if (edit !== undefined) {
    drawerTypeOverride.value = drawerTypeFromQuery(route.query.type);
    openDrawer(Number.parseInt(String(edit), 10) || -1);
  }
});
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto flex w-full max-w-[1220px] flex-col gap-5 px-7 pb-10 pt-7 xl:px-10">
        <!-- ── 页头主卡 + 协议筛选检索栏 ── -->
        <header class="atr-surface-hero flex flex-col gap-5 rounded-2xl border border-hairline px-7 py-6 shadow-hero">
          <div class="flex flex-wrap items-center justify-between gap-4">
            <div class="min-w-0">
              <div class="center-row gap-2">
                <span class="rounded-badge border border-hairline bg-well/80 px-2.5 py-0.5 font-num text-[10.5px] font-semibold tracking-[0.14em] text-ink-3">PROVIDER &amp; MODEL POOL</span>
              </div>
              <h1 class="mt-2.5 text-[28px] font-semibold tracking-[-0.024em] text-ink">模型与渠道</h1>
              <p class="mt-1 text-[14.5px] text-ink-2">集中管理上游 API 渠道（Provider）与模型列表，按协议分发给各个编程工具。</p>
            </div>
            <div class="flex flex-wrap items-center gap-2.5">
              <Button
                variant="secondary"
                size="lg"
                :disabled="batchTesting || anyAdapterTesting || filteredProviders.length === 0"
                @click="handleTestAll"
              >
                <span class="icon-[mdi--flash-outline] text-[15.5px] text-ink-2"></span>
                {{ batchTesting ? `测试中 ${batchCompleted}/${batchTotal}` : "测试全部" }}
              </Button>
              <Button variant="primary" size="lg" :disabled="appState.configSaving" @click="openDrawer(-1)">
                <span class="icon-[mdi--plus] text-[16px]" aria-hidden="true"></span>
                新增渠道
              </Button>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-3 border-t border-hairline pt-4">
            <SegmentedControl v-model="activeType" :options="typeSegments" aria-label="渠道协议" />
            <div class="center-row h-[38px] min-w-[200px] max-w-[340px] flex-1 gap-2.5 rounded-md border border-hairline bg-field px-3.5 text-[14px] transition focus-within:border-accent focus-within:bg-card focus-within:shadow-ring">
              <span class="icon-[mdi--magnify] shrink-0 text-[16px] text-ink-3"></span>
              <input
                v-model="searchQuery"
                class="min-w-0 flex-1 bg-transparent outline-none placeholder:text-ink-3"
                placeholder="搜渠道或 model ID"
              />
            </div>
            <span v-if="batchTesting" class="ml-auto rounded-badge border border-warn/30 bg-warn-tint px-3 py-1 font-num text-[12.5px] font-semibold text-warn-ink">
              正在测试 {{ batchCompleted }} / {{ batchTotal }}
            </span>
          </div>
        </header>

        <LocalAccountCard
          @state="(state) => (localAccountState = state)"
          @edit="openDrawer"
          @discover="(index) => openDrawer(index, true)"
        />

        <!-- 空态：还没有渠道 -->
        <div
          v-if="showEmptyState"
          class="rounded-2xl border border-dashed border-dash bg-card px-8 py-14 text-center shadow-soft"
        >
          <img :src="modelsArt" alt="不同形状的插头插进同一块插板的示意图" class="atr-art mx-auto w-[228px]" />
          <div class="mt-5 text-[20px] font-semibold tracking-[-0.015em] text-ink">还没有渠道</div>
          <div class="mx-auto mt-2.5 max-w-[440px] text-[14.5px] leading-[1.7] text-ink-2">
            填一个 Base URL 和 API Key，就能把模型列表拉进来批量勾选，不必逐个重复填。
          </div>
          <div class="mt-6 flex justify-center gap-3">
            <Button variant="primary" size="lg" @click="openDrawer(-1)">添加第一个渠道</Button>
            <Button variant="secondary" size="lg" @click="router.push('/guide')">各工具怎么接</Button>
          </div>
        </div>

        <div
          v-for="provider in filteredProviders"
          :key="providerKey(provider)"
          class="overflow-hidden rounded-2xl border bg-card shadow-soft transition"
          :class="expandedProviderKey === providerKey(provider)
            ? 'border-accent/60'
            : providerTestView(provider).failedRows.length
              ? 'border-danger-edge'
              : 'border-hairline hover:border-hairline-strong'"
        >
          <div class="flex flex-wrap items-center gap-x-4 gap-y-3 px-6 py-4">
            <!-- min-w 让两种协议徽标等宽,各行渠道名左缘对齐 -->
            <span class="center-row h-7 min-w-[116px] shrink-0 justify-center rounded-badge border border-hairline bg-well px-3 font-num text-[12px] font-semibold text-ink-2">
              {{ protocolLabel(provider) }}
            </span>

            <span class="min-w-[180px] flex-[1_1_260px]">
              <span class="block text-[16px] font-semibold leading-5 text-ink">{{ provider.displayName }}</span>
              <span class="mt-1 block break-all font-num text-[12.5px] leading-[1.5] text-ink-3">{{ providerSubtitle(provider) }}</span>
            </span>

            <span class="center-row shrink-0 gap-1.5 rounded-badge border border-hairline bg-well px-3 py-1 text-[12.5px] text-ink-2">
              <span class="font-num font-semibold text-ink">{{ enabledModels(provider).length }}</span> 模型
            </span>
            <Badge :tone="providerStatus(provider).tone" size="md">{{ providerStatus(provider).text }}</Badge>

            <span class="ml-auto flex shrink-0 items-center gap-1.5">
              <button
                type="button"
                class="grid size-[32px] shrink-0 cursor-pointer place-items-center rounded-md border border-hairline bg-well text-ink-2 outline-none transition hover:border-hairline-strong hover:bg-card hover:text-ink focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-40"
                :title="`测试 ${provider.displayName} 的全部模型`"
                :disabled="batchTesting || isProviderTesting(provider) || providerTestView(provider).total === 0"
                @click="handleTestProvider(provider)"
              >
                <span
                  v-if="isProviderTesting(provider)"
                  class="icon-[mingcute--loading-fill] atr-spin text-[15px]"
                ></span>
                <span v-else class="icon-[mdi--flash-outline] text-[15px]"></span>
              </button>

              <Button
                variant="secondary"
                size="sm"
                @click="openDrawer(appState.providers.indexOf(provider))"
              >编辑</Button>
              <Button
                v-if="expandedProviderKey === providerKey(provider) && provider.credentialSource !== 'local-codex'"
                variant="secondary"
                size="sm"
                @click="openCloneDrawer(provider)"
              >复制</Button>
              <button
                v-if="expandedProviderKey === providerKey(provider)"
                type="button"
                class="grid size-[32px] shrink-0 cursor-pointer place-items-center rounded-md border border-hairline bg-well text-ink-3 outline-none transition hover:border-danger-edge hover:bg-danger-tint hover:text-danger-ink focus-visible:shadow-ring"
                title="删除渠道"
                @click="handleDeleteProvider(provider)"
              >
                <span class="icon-[mdi--delete-outline] text-[15px]"></span>
              </button>
              <button
                type="button"
                class="grid size-[32px] shrink-0 cursor-pointer place-items-center rounded-md border outline-none transition focus-visible:shadow-ring"
                :class="expandedProviderKey === providerKey(provider)
                  ? 'border-accent/40 bg-accent-tint text-accent-ink'
                  : 'border-hairline bg-well text-ink-2 hover:border-hairline-strong hover:bg-card hover:text-ink'"
                :aria-label="expandedProviderKey === providerKey(provider) ? '收起模型' : '展开模型'"
                :aria-expanded="expandedProviderKey === providerKey(provider)"
                :aria-controls="providerResultsID(provider)"
                @click="toggleProvider(provider)"
              >
                <span class="icon-[mdi--chevron-down] text-[16px] transition-transform" :class="{ 'rotate-180': expandedProviderKey === providerKey(provider) }"></span>
              </button>
            </span>
          </div>

          <button
            v-if="expandedProviderKey !== providerKey(provider) && providerTestView(provider).failedRows.length"
            type="button"
            class="flex w-full cursor-pointer flex-wrap items-center gap-x-3 gap-y-2 border-t border-danger-edge bg-danger-surface px-6 py-3 text-left outline-none transition hover:bg-danger-tint focus-visible:shadow-ring"
            aria-expanded="false"
            :aria-controls="providerResultsID(provider)"
            @click="toggleProvider(provider)"
          >
            <span class="icon-[mdi--alert-circle] shrink-0 text-[16px] text-danger-ink"></span>
            <span class="shrink-0 text-[13.5px] font-semibold text-danger-deepink">失败模型</span>
            <span
              v-for="row in providerTestView(provider).failedRows.slice(0, 3)"
              :key="adapterTestKey(row.adapter)"
              class="max-w-[220px] truncate border-l border-danger-edge pl-3 font-num text-[12.5px] text-danger-ink"
              :title="row.adapter.modelID"
            >{{ row.adapter.displayName || row.adapter.modelID }}</span>
            <span v-if="providerTestView(provider).failedRows.length > 3" class="font-num text-[12.5px] text-danger-softink">
              +{{ providerTestView(provider).failedRows.length - 3 }}
            </span>
            <span class="ml-auto center-row shrink-0 gap-1.5 text-[13px] font-semibold text-danger-ink">
              查看详情 <span class="icon-[mdi--chevron-down] text-[15px]"></span>
            </span>
          </button>

          <div
            :id="providerResultsID(provider)"
            :hidden="expandedProviderKey !== providerKey(provider)"
          >
            <div
              v-if="expandedProviderKey === providerKey(provider)"
              class="border-t border-hairline bg-well/65 px-6 pb-6 pt-5"
            >
              <div class="mb-4 flex flex-wrap items-end gap-x-6 gap-y-3 border-b border-hairline pb-3.5">
                <div class="min-w-[220px] flex-1">
                  <div class="font-num text-[11px] font-semibold tracking-[0.14em] text-ink-3">检测结果</div>
                  <div class="mt-1 text-[13.5px] text-ink-2">
                    {{ providerTestView(provider).failed ? "失败项已置顶，展开后可查看上游原始响应。" : "每个已启用模型单独检测，结果互不影响。" }}
                  </div>
                </div>
                <div class="flex shrink-0 items-center gap-5 font-num text-[12.5px]">
                  <span class="text-ink-3"><strong class="mr-1 text-[17px] font-semibold text-ink">{{ providerTestView(provider).total }}</strong>总计</span>
                  <span class="text-accent-ink"><strong class="mr-1 text-[17px] font-semibold">{{ providerTestView(provider).passed }}</strong>通过</span>
                  <span :class="providerTestView(provider).failed ? 'text-danger-ink' : 'text-ink-3'"><strong class="mr-1 text-[17px] font-semibold">{{ providerTestView(provider).failed }}</strong>失败</span>
                  <span v-if="providerTestView(provider).running" class="text-warn-ink"><strong class="mr-1 text-[17px] font-semibold">{{ providerTestView(provider).running }}</strong>检测中</span>
                </div>
              </div>

              <div class="flex flex-col gap-2.5">
                <div
                  v-for="row in providerTestView(provider).orderedRows"
                  :key="adapterTestKey(row.adapter)"
                  class="overflow-hidden rounded-xl border bg-card shadow-soft"
                  :class="row.status === 'error' ? 'border-danger-edge' : 'border-hairline'"
                >
                  <div class="flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3.5">
                    <span
                      class="center-row h-7 shrink-0 gap-1.5 rounded-badge border px-2.5 text-[12px] font-semibold"
                      :class="rowStatusClasses(row.status)"
                    >
                      <span v-if="rowStatusIcon(row.status)" :class="rowStatusIcon(row.status)" class="text-[14px]"></span>
                      <span v-else class="size-[6px] rounded-full bg-dot"></span>
                      {{ resultStatusText(row.status) }}
                    </span>

                    <span class="min-w-[200px] flex-[1_1_280px]">
                      <span class="block break-all text-[14.5px] font-semibold leading-5" :class="row.status === 'error' ? 'text-danger-deepink' : 'text-ink'">
                        {{ row.adapter.displayName || row.adapter.modelID }}
                      </span>
                      <span
                        v-if="row.adapter.displayName && row.adapter.displayName !== row.adapter.modelID"
                        class="mt-0.5 block break-all font-num text-[12px] leading-[1.5]"
                        :class="row.status === 'error' ? 'text-danger-softink' : 'text-ink-3'"
                      >{{ row.adapter.modelID }}</span>
                    </span>

                    <template v-if="row.status === 'error'">
                      <span
                        v-for="meta in modelErrorMeta(row)"
                        :key="meta"
                        class="shrink-0 rounded-badge border border-danger-edge bg-danger-tint px-2.5 py-0.5 font-num text-[11.5px] font-medium text-danger-ink"
                      >{{ meta }}</span>
                      <ModelTestFreshness :row="row" />
                    </template>
                    <template v-else>
                      <span class="shrink-0 font-num text-[12.5px] text-ink-2">{{ modelParamsText(row.adapter) }}</span>
                      <span
                        v-if="row.status === 'success'"
                        class="center-row shrink-0 gap-2 rounded-badge border border-accent/30 bg-accent-tint px-2.5 py-0.5 font-num text-[12.5px] font-medium text-accent-ink"
                      >
                        <span class="size-[6px] rounded-full bg-accent"></span>{{ formatDuration(row.result?.firstTextTokenMS) }} 首字响应
                      </span>
                      <ModelTestFreshness :row="row" />
                      <button
                        type="button"
                        class="grid size-[30px] shrink-0 cursor-pointer place-items-center rounded-md border border-hairline bg-well text-ink-2 outline-none transition hover:border-hairline-strong hover:bg-card hover:text-ink focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-40"
                        title="测试这个模型"
                        :disabled="row.running || batchTesting"
                        @click="handleRetestOne(row)"
                      >
                        <span v-if="row.running" class="icon-[mingcute--loading-fill] atr-spin text-[14px]"></span>
                        <span v-else class="icon-[mdi--flash-outline] text-[14px]"></span>
                      </button>
                      <Button
                        variant="secondary"
                        size="sm"
                        @click="openDrawer(appState.providers.indexOf(provider))"
                      >调参</Button>
                    </template>
                  </div>

                  <div v-if="row.status === 'error'" class="border-t border-danger-edge bg-danger-code px-4 py-3.5">
                    <div class="flex flex-wrap items-start gap-x-4 gap-y-3">
                      <div class="min-w-[240px] flex-1">
                        <div class="font-num text-[10.5px] font-semibold tracking-[0.12em] text-danger-softink">失败原因</div>
                        <p class="mt-1.5 break-words text-[13.5px] font-medium leading-[1.65] text-danger-ink">
                          {{ modelErrorSummary(row) }}
                        </p>
                      </div>
                      <div class="flex shrink-0 items-center gap-2">
                        <Button
                          variant="secondary"
                          size="sm"
                          :disabled="row.running || batchTesting"
                          @click="handleRetestOne(row)"
                        >重测模型</Button>
                        <button
                          type="button"
                          class="center-row h-[31px] cursor-pointer gap-1.5 rounded border border-danger-edge bg-card px-3 text-[13px] font-semibold text-danger-ink outline-none transition hover:bg-danger-tint focus-visible:shadow-ring"
                          :aria-expanded="isErrorExpanded(row)"
                          :aria-controls="errorDetailID(row)"
                          @click="toggleErrorDetail(row)"
                        >
                          {{ isErrorExpanded(row) ? "收起原始响应" : "查看原始响应" }}
                          <span class="icon-[mdi--chevron-down] text-[14px] transition-transform" :class="{ 'rotate-180': isErrorExpanded(row) }"></span>
                        </button>
                      </div>
                    </div>
                    <ModelEndpointFallback :provider="provider" :row="row" :busy="row.running || batchTesting" :retest="(adapter) => handleRetestOne({ adapter })" />
                    <div :id="errorDetailID(row)" :hidden="!isErrorExpanded(row)">
                      <pre
                        v-if="isErrorExpanded(row)"
                        class="mt-3 max-h-52 overflow-auto whitespace-pre-wrap break-all rounded-lg border border-danger-edge bg-card px-3.5 py-3 font-num text-[12px] leading-[1.7] text-danger-ink"
                      >{{ modelErrorDetail(row) }}</pre>
                    </div>
                  </div>
                </div>
              </div>

              <div v-if="providerTestView(provider).total === 0" class="rounded-xl border border-hairline bg-card px-4 py-7 text-center text-[13.5px] text-ink-2">
                这个渠道还没有勾选任何模型，点「编辑」去挑几个。
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <ProviderDrawer
      :visible="drawerVisible"
      :index="drawerIndex"
      :clone-from="drawerCloneFrom"
      :discover-on-open="drawerDiscoverOnOpen"
      :default-type="drawerDefaultType"
      @close="closeDrawer"
      @saved="() => refreshModelAdapterTestResults().catch(() => {})"
    />
    <ModelTestCostConfirm ref="costConfirm" />
  </div>
</template>
