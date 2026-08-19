<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import LocalAccountCard from "@/components/providers/LocalAccountCard.vue";
import ProviderDrawer from "@/components/providers/ProviderDrawer.vue";
import { showModal } from "@/composables/useModal";
import {
  appState,
  buildModelAdapterTestRequestHash,
  deleteProviderAt,
  flattenProvidersToModelAdapters,
  formatDuration,
  getModelAdapterTestResult,
  refreshModelAdapterTestResults,
  reloadUserConfig,
  runModelAdapterTest,
} from "@/state/appState";
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();

const typeTabs = [
  { label: "全部", value: "all" },
  { label: "OpenAI 兼容", value: "openai" },
  { label: "Anthropic", value: "anthropic" },
];

const activeType = ref("all");
const searchQuery = ref("");
const expandedProviderKey = ref("");
const localAccountState = ref("not-logged-in");
const batchTesting = ref(false);
const batchCompleted = ref(0);
const batchTotal = ref(0);
const activeAdapterTests = ref({});
const drawerVisible = ref(false);
const drawerIndex = ref(-1);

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

function protocolIcon(provider) {
  return provider.type === "anthropic" ? "icon-[logos--claude-icon]" : "icon-[bxl--openai]";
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
  return `${buildModelAdapterTestRequestHash(adapter)}\n${adapter.displayName || adapter.modelID}`;
}

function isAdapterTestActive(adapter) {
  return Boolean(activeAdapterTests.value[adapterTestKey(adapter)]);
}

function setAdapterTestActive(adapter, active) {
  const next = { ...activeAdapterTests.value };
  const key = adapterTestKey(adapter);
  if (active) next[key] = true;
  else delete next[key];
  activeAdapterTests.value = next;
}

function providerTestRows(provider) {
  return flattenProvidersToModelAdapters([provider]).map((adapter) => {
    const result = getModelAdapterTestResult(adapter);
    const running = isAdapterTestActive(adapter) || result?.status === "running";
    return {
      adapter,
      result,
      running,
      status: running ? "running" : result?.status || "idle",
    };
  });
}

function providerStatus(provider) {
  const rows = providerTestRows(provider);
  if (rows.length === 0) return { tone: "neutral", text: "未选择模型" };
  const running = rows.filter((row) => row.status === "running").length;
  if (running > 0) return { tone: "warn", text: `测试中 ${rows.length - running}/${rows.length}` };
  const failed = rows.filter((row) => row.status === "error").length;
  const passed = rows.filter((row) => row.status === "success").length;
  if (failed > 0) return { tone: "danger", text: `${passed} 通过 · ${failed} 失败` };
  if (passed === rows.length) return { tone: "accent", text: `${passed}/${rows.length} 通过` };
  if (passed > 0) return { tone: "accent", text: `${passed}/${rows.length} 通过` };
  return { tone: "neutral", text: "尚未测试" };
}

function modelParamsText(adapter) {
  const effort = adapter.type === "anthropic" ? adapter.anthropicThinkingEffort : adapter.reasoningEffort;
  const effortLabels = { low: "低", medium: "中", high: "高", xhigh: "极高", max: "最高" };
  const context = adapter.contextWindowTokens > 0
    ? `${Math.round(adapter.contextWindowTokens / 1000)}K`
    : "默认";
  return `思考强度 ${effortLabels[effort] || "中"} · 上下文 ${context}`;
}

function modelErrorDetail(row) {
  const error = String(row.result?.error || "").trim();
  const raw = String(row.result?.rawResponse || "").trim();
  if (raw && error && raw !== error) return `${error}\n\n${raw}`;
  return raw || error || "上游没有返回更多错误详情。";
}

function toggleProvider(provider) {
  const key = providerKey(provider);
  expandedProviderKey.value = expandedProviderKey.value === key ? "" : key;
}

function openDrawer(index) {
  drawerIndex.value = index;
  drawerVisible.value = true;
}

function closeDrawer() {
  drawerVisible.value = false;
  if (route.query.edit !== undefined) {
    router.replace({ path: "/models" });
  }
}

async function handleDeleteProvider(provider) {
  const index = appState.providers.indexOf(provider);
  if (index < 0) return;
  const confirmed = await showModal({
    title: `删除 ${provider.displayName}？`,
    content: `会一并移除其中 ${enabledModels(provider).length} 个已启用模型，Cursor 的模型列表随即更新。`,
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
  return providerTestRows(provider).some((row) => row.running);
}

// 单渠道测试：把这份 Base URL + Key 下的模型全跑一遍，用来判断这条渠道是否还有效。
async function handleTestProvider(provider) {
  const adapters = flattenProvidersToModelAdapters([provider]);
  if (adapters.length === 0 || batchTesting.value || isProviderTesting(provider)) return;
  await runTestQueue(adapters, 6, false);
}

onMounted(async () => {
  await reloadUserConfig({ modelAdaptersOnly: true }).catch(() => {});
  const edit = route.query.edit;
  if (edit !== undefined) {
    openDrawer(Number.parseInt(String(edit), 10) || -1);
  }
});
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <header class="flex flex-wrap items-end gap-x-5 gap-y-3 px-6 pb-5 pt-[26px] xl:px-10">
      <h1 class="min-w-0 text-[26px] font-semibold tracking-[-0.02em]">模型</h1>
      <div class="ml-auto flex items-center gap-2.5">
        <Button
          variant="secondary"
          size="lg"
          :disabled="batchTesting || anyAdapterTesting || filteredProviders.length === 0"
          @click="handleTestAll"
        >
          <span class="icon-[mdi--flash-outline] text-[15px] text-warn-ink"></span>
          {{ batchTesting ? `测试中 ${batchCompleted}/${batchTotal}` : "测试全部" }}
        </Button>
        <Button variant="primary" size="lg" :disabled="appState.configSaving" @click="openDrawer(-1)">新增 Provider</Button>
      </div>
    </header>

    <div class="flex flex-wrap items-center gap-3 px-6 pb-3 xl:px-10">
      <SegmentedControl v-model="activeType" :options="typeSegments" aria-label="Provider 类型" />
      <div class="center-row h-[38px] min-w-[180px] max-w-[320px] flex-1 gap-2.5 rounded bg-field px-3.5 text-[14px]">
        <span class="icon-[mdi--magnify] shrink-0 text-[15px] text-ink-3"></span>
        <input
          v-model="searchQuery"
          class="min-w-0 flex-1 bg-transparent outline-none placeholder:text-ink-3"
          placeholder="搜 Provider 或 model ID"
        />
      </div>
      <span v-if="batchTesting" class="ml-auto text-[13.5px] text-ink-3">正在测试 {{ batchCompleted }} / {{ batchTotal }}</span>
    </div>

    <!-- [&>*]:shrink-0：滚动容器是 flex column，不锁死收缩的话卡片会被压扁而不是撑出滚动条 -->
    <div class="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-6 pb-8 pt-3 xl:px-10 [&>*]:shrink-0">
      <LocalAccountCard
        @state="(state) => (localAccountState = state)"
        @edit="openDrawer"
      />

      <!-- 空态：还没有 Provider -->
      <div
        v-if="showEmptyState"
        class="rounded-2xl border border-dashed border-dash bg-well px-8 py-14 text-center"
      >
        <div class="mx-auto grid size-14 place-items-center rounded-3xl bg-accent-tint font-num text-[20px] font-medium text-accent-ink">+</div>
        <div class="mt-5 text-[20px] font-semibold tracking-[-0.01em]">还没有 Provider</div>
        <div class="mx-auto mt-2.5 max-w-[420px] text-[15px] leading-[1.7] text-ink-2">
          填一个 Base URL 和 API Key，就能把模型列表拉进来批量勾选，不必逐个重复填。
        </div>
        <div class="mt-6 flex justify-center gap-3">
          <Button variant="primary" size="lg" @click="openDrawer(-1)">添加第一个 Provider</Button>
          <Button variant="secondary" size="lg" @click="router.push('/guide')">看指南</Button>
        </div>
      </div>

      <div
        v-for="provider in filteredProviders"
        :key="providerKey(provider)"
        class="overflow-hidden rounded-2xl bg-card transition-shadow"
        :class="expandedProviderKey === providerKey(provider)
          ? 'shadow-[0_0_0_1.5px_rgb(var(--atr-accent))]'
          : 'shadow-card'"
      >
        <div class="flex items-center gap-4 px-[22px] py-[18px]">
          <span
            class="grid size-10 shrink-0 place-items-center rounded-xl bg-chip"
            :title="provider.type === 'anthropic' ? 'Anthropic 协议' : 'OpenAI 兼容协议'"
          >
            <span :class="protocolIcon(provider)" class="text-[19px]"></span>
          </span>
          <span class="min-w-0 flex-1">
            <span class="block truncate text-[16.5px] font-semibold">{{ provider.displayName }}</span>
            <span class="mt-[3px] block truncate font-num text-[13.5px] text-ink-3">{{ providerSubtitle(provider) }}</span>
          </span>

          <!-- 窄窗口把模型胶囊收成计数，否则会把 host · key 那行挤到省略号 -->
          <span v-if="expandedProviderKey !== providerKey(provider)" class="hidden shrink-0 gap-1.5 xl:flex">
            <span
              v-for="model in enabledModels(provider).slice(0, 3)"
              :key="model.id || model.modelID"
              class="center-row h-[26px] max-w-[180px] truncate rounded-sm bg-chip px-2.5 font-num text-[13px] text-ink-1"
            >{{ model.modelID }}</span>
            <span
              v-if="enabledModels(provider).length > 3"
              class="center-row h-[26px] rounded-sm border border-dashed border-dash px-2.5 font-num text-[13px] text-ink-3"
            >+{{ enabledModels(provider).length - 3 }}</span>
          </span>
          <span
            v-if="expandedProviderKey !== providerKey(provider) && enabledModels(provider).length"
            class="center-row h-[26px] shrink-0 rounded-sm bg-chip px-2.5 font-num text-[13px] text-ink-2 xl:hidden"
          >{{ enabledModels(provider).length }} 模型</span>

          <Badge :tone="providerStatus(provider).tone" size="md">{{ providerStatus(provider).text }}</Badge>

          <button
            type="button"
            class="grid size-8 shrink-0 place-items-center rounded text-ink-3 transition-colors hover:bg-chip hover:text-warn-ink disabled:opacity-40"
            :title="`测试 ${provider.displayName} 的全部模型`"
            :disabled="batchTesting || isProviderTesting(provider) || providerTestRows(provider).length === 0"
            @click="handleTestProvider(provider)"
          >
            <span
              v-if="isProviderTesting(provider)"
              class="icon-[mingcute--loading-fill] atr-spin text-[16px]"
            ></span>
            <span v-else class="icon-[mdi--flash-outline] text-[16px]"></span>
          </button>

          <Button
            v-if="expandedProviderKey === providerKey(provider)"
            variant="secondary"
            size="sm"
            @click="openDrawer(appState.providers.indexOf(provider))"
          >编辑</Button>
          <button
            v-if="expandedProviderKey === providerKey(provider)"
            type="button"
            class="grid size-8 shrink-0 place-items-center rounded text-ink-3 transition-colors hover:text-danger-ink"
            title="删除 Provider"
            @click="handleDeleteProvider(provider)"
          >
            <span class="icon-[mdi--delete-outline] text-[16px]"></span>
          </button>
          <button
            type="button"
            class="grid size-8 shrink-0 place-items-center rounded transition-colors"
            :class="expandedProviderKey === providerKey(provider) ? 'bg-chip text-ink-1' : 'text-ink-3 hover:text-ink'"
            :aria-label="expandedProviderKey === providerKey(provider) ? '收起模型' : '展开模型'"
            @click="toggleProvider(provider)"
          >
            <span class="icon-[mdi--chevron-down] text-[16px] transition-transform" :class="{ 'rotate-180': expandedProviderKey === providerKey(provider) }"></span>
          </button>
        </div>

        <div v-if="expandedProviderKey === providerKey(provider)" class="flex flex-col gap-2 bg-well-2 px-[22px] pb-5 pt-1.5">
          <div
            v-for="row in providerTestRows(provider)"
            :key="adapterTestKey(row.adapter)"
            :class="row.status === 'error'
              ? 'rounded-lg border border-danger-edge bg-danger-surface px-4 py-3.5'
              : 'rounded-lg bg-card px-4 py-3.5'"
          >
            <div class="flex items-center gap-3.5">
              <!-- 未测试用中性圆点，别用打勾框：这些模型已经启用，不是待勾选项 -->
              <span
                class="grid size-[22px] shrink-0 place-items-center rounded-sm text-[12px]"
                :class="{
                  'bg-accent text-accent-on': row.status === 'success',
                  'bg-danger text-danger-on': row.status === 'error',
                  'bg-chip': row.status === 'idle',
                  'bg-warn text-danger-on': row.status === 'running',
                }"
              >
                <span v-if="row.status === 'success'" class="icon-[mdi--check]"></span>
                <span v-else-if="row.status === 'error'">!</span>
                <span v-else-if="row.status === 'running'" class="icon-[mingcute--loading-fill] atr-spin"></span>
                <span v-else class="size-[6px] rounded-full bg-dot"></span>
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[15px] font-semibold" :class="row.status === 'error' ? 'text-danger-deepink' : ''">
                  {{ row.adapter.displayName || row.adapter.modelID }}
                </span>
                <span class="block truncate font-num text-[13px]" :class="row.status === 'error' ? 'text-danger-softink' : 'text-ink-3'">
                  {{ row.adapter.modelID }}
                </span>
              </span>
              <span v-if="row.status === 'error'" class="shrink-0 text-[13.5px] font-medium text-danger-ink">
                {{ row.result?.error || "模型测试失败" }}
              </span>
              <span v-else class="shrink-0 text-[13.5px] text-ink-2">{{ modelParamsText(row.adapter) }}</span>
              <span
                v-if="row.status === 'success'"
                class="center-row shrink-0 gap-2 font-num text-[13.5px] text-accent-deepink"
              >
                <span class="size-[7px] rounded-full bg-accent"></span>{{ formatDuration(row.result?.firstTextTokenMS) }}
              </span>
              <Button
                v-if="row.status === 'error'"
                variant="secondary"
                size="sm"
                :disabled="row.running"
                @click="handleRetestOne(row)"
              >重测</Button>
              <template v-else>
                <button
                  type="button"
                  class="grid size-[30px] shrink-0 place-items-center rounded bg-chip text-ink-2 transition-colors hover:text-warn-ink disabled:opacity-40"
                  title="测试这个模型"
                  :disabled="row.running || batchTesting"
                  @click="handleRetestOne(row)"
                >
                  <span v-if="row.running" class="icon-[mingcute--loading-fill] atr-spin text-[14px]"></span>
                  <span v-else class="icon-[mdi--flash-outline] text-[14px]"></span>
                </button>
                <Button
                  variant="ghost"
                  size="sm"
                  class="!bg-chip"
                  @click="openDrawer(appState.providers.indexOf(provider))"
                >调参</Button>
              </template>
            </div>
            <pre
              v-if="row.status === 'error'"
              class="mt-3 max-h-40 overflow-auto whitespace-pre-wrap break-all rounded bg-danger-code px-3.5 py-3 font-num text-[12.5px] leading-[1.7] text-danger-ink"
            >{{ modelErrorDetail(row) }}</pre>
          </div>

          <div v-if="providerTestRows(provider).length === 0" class="rounded-lg bg-card px-4 py-6 text-center text-[13.5px] text-ink-3">
            这个 Provider 还没有勾选任何模型，点「编辑」去挑几个。
          </div>
        </div>
      </div>
    </div>

    <ProviderDrawer
      :visible="drawerVisible"
      :index="drawerIndex"
      :default-type="activeType === 'all' ? 'openai' : activeType"
      @close="closeDrawer"
      @saved="() => refreshModelAdapterTestResults().catch(() => {})"
    />
  </div>
</template>
