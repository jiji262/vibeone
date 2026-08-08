<script setup>
import Button from "@/components/ui/Button.vue";
import Select from "@/components/ui/Select.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META, REASONING_EFFORT_OPTIONS } from "@/components/clients/clientMeta";
import TakeoverControls from "@/components/clients/TakeoverControls.vue";
import TakeoverWizard from "@/components/clients/TakeoverWizard.vue";
import TierMappingTable from "@/components/clients/TierMappingTable.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { applyClientTakeover, restoreClientTakeover } from "@/services/clientApi";
import { appState, reloadUserConfig, saveClientBinding, syncServiceState, toUserError } from "@/state/appState";
import {
  CLIENT_CLAUDE_CODE,
  CLIENT_CODEX,
  CLIENT_IDS,
  CLIENT_PROVIDER_TYPE,
  normalizeClientBinding,
} from "@/state/clientBindings";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

const route = useRoute();
const router = useRouter();
const message = useMessage();

const clientId = computed(() => {
  const id = String(route.query.id || "");
  return CLIENT_IDS.includes(id) ? id : "";
});
const meta = computed(() => CLIENT_META[clientId.value] || { name: "", icon: "", relayPath: "" });
const providerTypeLabel = computed(() => (CLIENT_PROVIDER_TYPE[clientId.value] === "anthropic" ? "Anthropic" : "OpenAI 兼容"));

const binding = reactive(normalizeClientBinding(CLIENT_CLAUDE_CODE, null));
const saving = ref(false);
const wizardVisible = ref(false);

// syncFromState:后端权威值 → 本地编辑对象。保存失败/外部变更都回到这条路径。
function syncFromState() {
  Object.assign(binding, normalizeClientBinding(clientId.value, appState.clients?.[clientId.value]));
}

const compatibleProviders = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[clientId.value]),
);

const relayBaseURL = computed(() => {
  const addr = appState.relayListenAddr || "127.0.0.1:18081";
  return `http://${addr}${meta.value.relayPath}`;
});

function formatHost(value) {
  const text = String(value || "").trim();
  if (!text) return "-";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

// persist:所有编辑动作即改即存(「点卡即切热生效」的实现);失败回滚到后端权威值。
async function persist(successText = "") {
  if (saving.value) return false;
  saving.value = true;
  try {
    const result = await saveClientBinding(clientId.value, {
      ...binding,
      tierOverrides: { ...binding.tierOverrides },
      integrations: { ...binding.integrations },
    });
    if (!result.ok) {
      await showModal({ title: "保存失败", content: result.error, showCancel: false });
      syncFromState();
      return false;
    }
    syncFromState();
    if (successText) message.success(successText);
    return true;
  } finally {
    saving.value = false;
  }
}

async function handleToggleEnabled(next) {
  if (next && !binding.primaryProviderId) {
    // 从未配置过 → 走三步向导而不是裸开开关。
    wizardVisible.value = true;
    return;
  }
  if (!next) {
    // 停用走引擎单入口:RestoreClientTakeover 引擎内「先关持久化开关,再恢复 live」
    // (Plan 2 契约第 6 条),前端不预先保存 enabled=false,避免双写;
    // 完成后重载权威配置,把引擎写回的开关状态同步进 appState.clients。
    if (saving.value) return;
    saving.value = true;
    try {
      await restoreClientTakeover(clientId.value);
      message.success("已停用接管并恢复原始配置");
    } catch (error) {
      await showModal({ title: "恢复失败", content: toUserError(error), showCancel: false });
    } finally {
      await reloadUserConfig().catch(() => {});
      syncFromState();
      saving.value = false;
    }
    return;
  }
  binding.enabled = true;
  if (!(await persist())) return;
  try {
    await applyClientTakeover(clientId.value);
    message.success("已开启接管并写入客户端配置");
  } catch (error) {
    // Plan 2 契约第 5 条:apply 失败开关保持开、状态以 drift 呈现,
    // 前端不回滚开关;漂移横幅(TakeoverControls)提供「重新应用 / 停用接管」。
    await showModal({ title: "接管写入失败", content: toUserError(error), showCancel: false });
  }
}

async function handleSelectPrimary(providerId) {
  if (binding.primaryProviderId === providerId) return;
  binding.primaryProviderId = providerId;
  await persist("主 Provider 已切换,立即生效");
}

async function handleOverrideChange({ tier, target }) {
  if (target) {
    binding.tierOverrides = { ...binding.tierOverrides, [tier]: target };
  } else {
    const next = { ...binding.tierOverrides };
    delete next[tier];
    binding.tierOverrides = next;
  }
  await persist(target ? "档位覆写已生效" : "已恢复跟随主 Provider");
}

async function handleIntegrationChange(key, next) {
  binding.integrations = { ...binding.integrations, [key]: next };
  await persist();
}

async function handleReasoningEffortChange(effort) {
  binding.reasoningEffort = effort;
  await persist();
}

function handleCopyRelayURL() {
  copyTextToClipboard(relayBaseURL.value);
  message.success("已复制中继地址");
}

function goBack() {
  router.push("/client-config");
}

function goCreateProvider() {
  router.push({ path: "/model-editor", query: { index: "-1", type: CLIENT_PROVIDER_TYPE[clientId.value] } });
}

// 外部变更(托盘切换 / user-config:changed 广播)时,非保存中即跟随权威值。
watch(
  () => appState.clients?.[clientId.value],
  () => {
    if (!saving.value) syncFromState();
  },
  { deep: true },
);

onMounted(async () => {
  if (!clientId.value) {
    router.replace("/client-config");
    return;
  }
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  syncFromState();
  if (String(route.query.wizard || "") === "1" && !binding.enabled) {
    wizardVisible.value = true;
  }
});
</script>

<template>
  <div class="h-full min-h-0 overflow-y-auto">
    <div class="mx-auto max-w-[1180px] px-[30px] pb-12 pt-[26px]">
      <!-- 页头 -->
      <div class="mb-4 flex flex-wrap items-end justify-between gap-4">
        <div>
          <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-faint">CLIENT · 详情</div>
          <h1 class="mt-1.5 flex items-center gap-2.5 text-[19px] font-bold leading-[1.2] tracking-[-0.01em] text-white">
            <span :class="meta.icon" class="text-[18px]"></span>{{ meta.name }}
          </h1>
        </div>
        <Button variant="default" @click="goBack">← 返回列表</Button>
      </div>

      <div class="grid grid-cols-1 items-start gap-4 lg:grid-cols-[340px_minmax(0,1fr)]">
        <!-- 左:接管控制(sticky) -->
        <section class="flex flex-col gap-[18px] border border-edge-strong bg-surface p-5 shadow-print lg:sticky lg:top-0">
          <div class="flex flex-col gap-3">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">① 接管</div>
            <Switch
              :enabled="binding.enabled"
              :busy="saving"
              label="接管该客户端"
              description="流量经本地中继,切换 Provider 免重启热生效。"
              @change="handleToggleEnabled"
            />
            <Button v-if="!binding.enabled" variant="primary" :disabled="saving" @click="wizardVisible = true">首次接管向导</Button>
          </div>

          <div class="flex flex-col gap-2 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">② 中继地址</div>
            <button
              type="button"
              class="flex items-center justify-between gap-2 border border-dashed border-edge px-2.5 py-2 text-left font-num text-[11px] text-ink-mute transition-colors hover:border-brand hover:text-brand"
              title="点击复制"
              @click="handleCopyRelayURL"
            >
              <span class="truncate">{{ relayBaseURL }}</span><span class="shrink-0">⧉</span>
            </button>
            <span class="text-[11px] leading-5 text-ink-faint">接管后写入客户端配置的地址(只读)。客户端状态栏显示的模型名是 cursorhub- 前缀稳定别名,真实指向见右侧档位映射。</span>
          </div>

          <!-- ③ 联动:开关经 SaveUserConfig 钩子由 Plan 3 的声明式同步引擎消费,
               保存即生效(desktopApp/vscodeExtension 需接管启用且服务运行)。 -->
          <div v-if="clientId === CLIENT_CLAUDE_CODE" class="flex flex-col gap-1 border-t border-edge-soft pt-4">
            <div class="mb-1 font-num text-[10px] font-bold tracking-[0.16em] text-brand">③ 联动</div>
            <Switch compact :enabled="binding.integrations.desktopApp" :busy="saving" label="Claude 桌面 App" description="接管启用且服务运行时,将桌面 App 切到本地网关;需重启 Claude 桌面 App 生效。" @change="(next) => handleIntegrationChange('desktopApp', next)" />
            <Switch compact :enabled="binding.integrations.vscodeExtension" :busy="saving" label="VS Code 扩展" description="接管启用且服务运行时写入扩展标记;关闭仅移除本应用写入的标记。" @change="(next) => handleIntegrationChange('vscodeExtension', next)" />
            <Switch compact :enabled="binding.integrations.skipOnboarding" :busy="saving" label="跳过首次引导" description="写入引导完成标记,跳过 Claude Code 首次引导;关闭不回收标记。" @change="(next) => handleIntegrationChange('skipOnboarding', next)" />
          </div>

          <div v-if="clientId === CLIENT_CODEX" class="flex flex-col gap-1.5 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">③ 推理强度</div>
            <Select :model-value="binding.reasoningEffort" :options="REASONING_EFFORT_OPTIONS" aria-label="推理强度" @update:model-value="handleReasoningEffortChange" />
          </div>

          <div class="flex flex-col gap-2 border-t border-edge-soft pt-4">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-brand">④ 恢复与修复</div>
            <TakeoverControls :client-id="clientId" />
          </div>
        </section>

        <!-- 右:主 Provider + 档位映射 -->
        <div class="flex min-w-0 flex-col gap-4">
          <section class="border border-edge-strong bg-surface p-5 shadow-print">
            <h2 class="text-[15px] font-bold text-white">主 Provider</h2>
            <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">只列出协议兼容({{ providerTypeLabel }})的 Provider;点卡即切,热生效无需重启客户端。</p>
            <div v-if="compatibleProviders.length === 0" class="mt-4 flex flex-col items-start gap-3 border border-dashed border-edge-strong bg-surface-base p-4">
              <span class="text-[12.5px] text-ink-mute">统一池里还没有{{ providerTypeLabel }}型 Provider。</span>
              <Button variant="primary" @click="goCreateProvider">去新增 Provider</Button>
            </div>
            <div v-else class="mt-4 grid grid-cols-1 gap-2.5 md:grid-cols-2">
              <button
                v-for="provider in compatibleProviders"
                :key="provider.id"
                type="button"
                class="flex items-center gap-3 border px-3.5 py-3 text-left transition-colors disabled:opacity-60"
                :class="provider.id === binding.primaryProviderId ? 'border-brand bg-brand-tint shadow-print' : 'border-edge-strong bg-surface-base hover:border-edge-ink'"
                :disabled="saving"
                @click="handleSelectPrimary(provider.id)"
              >
                <span class="grid size-[30px] shrink-0 place-items-center border border-edge bg-surface"><span :class="meta.icon" class="text-[14px]"></span></span>
                <span class="min-w-0 flex-1">
                  <span class="block truncate text-[13px] font-bold">{{ provider.displayName }}</span>
                  <span class="block truncate font-num text-[10px] text-ink-faint">{{ formatHost(provider.baseURL) }}</span>
                </span>
                <span v-if="provider.id === binding.primaryProviderId" class="icon-[mdi--check-circle] shrink-0 text-[15px] text-brand"></span>
              </button>
            </div>
          </section>

          <section class="border border-edge-strong bg-surface p-5 shadow-print">
            <h2 class="text-[15px] font-bold text-white">档位映射</h2>
            <p class="mt-1 text-[11.5px] leading-5 text-ink-faint">每档默认跟随主 Provider 按模型名自动匹配;覆写档带徽标,切换主 Provider 时保持不变。</p>
            <div class="mt-4">
              <TierMappingTable :client-id="clientId" :binding="binding" :providers="appState.providers" @change="handleOverrideChange" />
            </div>
          </section>
        </div>
      </div>
    </div>
    <TakeoverWizard v-model:visible="wizardVisible" :client-id="clientId" @done="syncFromState" />
  </div>
</template>
