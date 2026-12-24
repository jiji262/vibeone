<script setup>
// 中继页「开始使用」清单。
// 只做导航:「选择工具」「收起」「我已在 Cursor 里用上了」只存前端 localStorage,
// 不写 config.yaml,所以不破中继页「只读」的约定。完成判定全在 state/onboarding.js。
import ToolPathSteps from "@/components/onboarding/ToolPathSteps.vue";
import Button from "@/components/ui/Button.vue";
import SegmentedControl from "@/components/ui/SegmentedControl.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { appState } from "@/state/appState";
import { CLIENT_CODEX } from "@/state/clientBindings";
import {
  ONBOARDING_TOOLS,
  checklistToolDone,
  checklistVisible,
  enabledModelCount,
  matchingProviderCount,
  onboardingSnapshot,
  readChecklistPrefs,
  stepStatus,
  writeChecklistPrefs,
} from "@/state/onboarding";
import { UI_CLIENT_CURSOR } from "@/state/uiClients";
import { isWindows } from "@/utils/isWindows";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";

const router = useRouter();

// 隐私模式等环境下读 window.localStorage 本身就会抛错;拿不到就当没有存储,偏好只在本次会话有效。
function checklistStorage() {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

const prefs = ref(readChecklistPrefs(checklistStorage()));

function updatePrefs(patch) {
  prefs.value = writeChecklistPrefs(checklistStorage(), { ...prefs.value, ...patch });
}

// 快照由 onboarding.js 统一拼,与中继页「已接入」计数同一口径;cursorConfirmed 来自本清单的前端偏好,不来自后端。
const snapshot = computed(() => onboardingSnapshot(appState, prefs.value));

const visible = computed(() => checklistVisible(snapshot.value));

const providerDone = computed(() => matchingProviderCount(UI_CLIENT_CURSOR, appState.providers) > 0);

// 句子拼成单个模板字面量,确保 static-i18n-plugin 抽出完整的双占位符翻译单元。
const providerNote = computed(() => (providerDone.value
  ? `已有 ${appState.providers.length} 个渠道，共 ${enabledModelCount(appState.providers)} 个启用模型`
  : "填 Base URL 和 API Key，拉回模型列表后勾选要用的模型。Grok Build 两种协议都能用；Claude Code 只用 Anthropic 协议渠道，Codex 只用 OpenAI 兼容渠道。"));

const selectedTool = computed(() => prefs.value.tool);
// 第一行只认「有任何可用渠道」;所选工具已有协议匹配的渠道时才隐藏工具步骤里的「添加渠道」,
// 否则只有 OpenAI 兼容渠道的用户选 Claude Code 会看到第一行已打勾,却不知道还缺一个 Anthropic 协议渠道。
const hiddenToolSteps = computed(() =>
  (matchingProviderCount(selectedTool.value, appState.providers) > 0 ? ["provider"] : []));
const connectTitle = computed(() =>
  (selectedTool.value ? `接入 ${CLIENT_META[selectedTool.value].name}` : "完成接入"));

const rows = computed(() => [
  { key: "provider", title: "添加一个渠道（Provider）", note: providerNote.value, done: providerDone.value },
  {
    key: "tool",
    title: "选择要接入的工具",
    note: "三个工具的接法不同。这里的选择只决定下面显示哪条路，不会改动任何配置。",
    done: selectedTool.value !== "",
  },
  {
    key: "connect",
    title: connectTitle.value,
    note: selectedTool.value
      ? ""
      : "选好工具后，这里列出剩下的动作：Grok Build 要安装本机根证书并完全重开；Claude Code 和 Codex 开始接管后，要新开一个终端会话。",
    done: selectedTool.value !== "" && checklistToolDone(selectedTool.value, snapshot.value),
  },
]);

const doneCount = computed(() => rows.value.filter((row) => row.done).length);
const progressPercent = computed(() => Math.round((doneCount.value / rows.value.length) * 100));
const progressText = computed(() => `已完成 ${doneCount.value} / ${rows.value.length}`);

// Codex 接管会暂时移走 config.toml 的部分设置、整份替换 auth.json,与指南、Codex 页一样标 Beta。
const toolOptions = ONBOARDING_TOOLS.map((toolID) => ({
  label: CLIENT_META[toolID].name,
  value: toolID,
  badge: toolID === CLIENT_CODEX ? "Beta" : undefined,
}));

function goProvider() {
  router.push(providerDone.value ? "/models" : "/models?edit=-1");
}

// 重开与选模型探测不到(首条请求信号未上线),只能由用户在最后一步手动确认。
// 证书还没装时不给确认入口:那时不可能用上,点了只会造成「证书未装、选模型已打勾」的矛盾。
function showCursorConfirm(step, done) {
  return selectedTool.value === UI_CLIENT_CURSOR && step.key === "pick" && !done
    && stepStatus(UI_CLIENT_CURSOR, snapshot.value).cert === "done";
}
</script>

<template>
  <section v-if="visible" class="overflow-hidden rounded-2xl border border-hairline bg-card shadow-soft" aria-labelledby="start-checklist-title">
    <div class="h-[3px] w-full bg-well">
      <div class="h-full bg-accent transition-all duration-300" :style="{ width: `${progressPercent}%` }"></div>
    </div>

    <header
      class="flex flex-wrap items-center gap-x-3 gap-y-1 bg-well/55 px-6 py-4"
      :class="{ 'border-b border-hairline': !prefs.collapsed }"
    >
      <span class="rounded-badge border border-accent/25 bg-accent-tint px-2.5 py-0.5 font-num text-[11px] font-semibold tracking-[0.12em] text-accent-ink">ONBOARDING</span>
      <h2 id="start-checklist-title" class="text-[15.5px] font-semibold text-ink">{{ appState.providers.length ? "开始使用" : "欢迎使用 VibeOne" }}</h2>
      <span class="rounded-badge border border-hairline bg-card px-2.5 py-0.5 font-num text-[12px] font-medium text-ink-2">{{ progressText }}</span>
      <button
        type="button"
        class="center-row ml-auto cursor-pointer gap-1 rounded-md border border-transparent px-2.5 py-1 text-[13px] font-medium text-ink-2 outline-none transition hover:border-hairline hover:bg-card hover:text-ink focus-visible:shadow-ring"
        :aria-expanded="!prefs.collapsed"
        @click="updatePrefs({ collapsed: !prefs.collapsed })"
      >
        {{ prefs.collapsed ? "展开" : "收起" }}
        <span
          class="text-[16px]"
          :class="prefs.collapsed ? 'icon-[mdi--chevron-down]' : 'icon-[mdi--chevron-up]'"
          aria-hidden="true"
        ></span>
      </button>
    </header>

    <p v-if="!prefs.collapsed && !appState.providers.length" class="px-6 pt-4 text-[13.5px] leading-relaxed text-ink-2">
      VibeOne 免费开源，无需注册。使用自己的 API Key 时，模型服务商可能按用量收费。
    </p>
    <ol v-if="!prefs.collapsed" class="divide-y divide-hairline">
      <li v-for="(row, index) in rows" :key="row.key" class="flex items-start gap-4 px-6 py-5">
        <span
          class="grid size-8 shrink-0 place-items-center rounded-lg border font-num text-[12px] font-semibold"
          :class="row.done
            ? 'border-accent/40 bg-accent-tint text-accent-ink'
            : 'border-hairline bg-well text-ink-2'"
        >
          <template v-if="row.done">
            <span class="icon-[mdi--check] text-[15px]" aria-hidden="true"></span>
            <span class="sr-only">已完成</span>
          </template>
          <template v-else>0{{ index + 1 }}</template>
        </span>

        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-x-5 gap-y-3">
            <div class="min-w-[220px] flex-1">
              <h3 class="text-[15px] font-semibold leading-[1.45] text-ink">{{ row.title }}</h3>
              <p v-if="row.note" class="mt-1 text-[13.5px] leading-[1.65] text-ink-2">{{ row.note }}</p>
            </div>
            <Button v-if="row.key === 'provider'" variant="secondary" size="sm" @click="goProvider">
              {{ providerDone ? "查看渠道" : "添加渠道" }}
            </Button>
            <SegmentedControl
              v-else-if="row.key === 'tool'"
              :model-value="selectedTool"
              :options="toolOptions"
              aria-label="选择要接入的工具"
              @update:model-value="(tool) => updatePrefs({ tool })"
            />
          </div>

          <div v-if="row.key === 'connect' && selectedTool" class="mt-4 rounded-xl border border-hairline bg-well/75 px-4 py-4">
            <ToolPathSteps
              :tool="selectedTool"
              :snapshot="snapshot"
              variant="compact"
              :is-windows="isWindows"
              :hide-steps="hiddenToolSteps"
            >
              <template #extra="{ step, done }">
                <Button
                  v-if="showCursorConfirm(step, done)"
                  variant="text"
                  size="sm"
                  @click="updatePrefs({ cursorConfirmed: true })"
                >我已在 Grok Build 里用上了</Button>
              </template>
            </ToolPathSteps>
          </div>
        </div>
      </li>
    </ol>
  </section>
</template>
