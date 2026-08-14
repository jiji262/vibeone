<script setup>
import { Browser } from "@wailsio/runtime";
import Button from "@/components/ui/Button.vue";
import Switch from "@/components/ui/Switch.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import ClientSecondarySettings from "@/components/clients/ClientSecondarySettings.vue";
import TakeoverControls from "@/components/clients/TakeoverControls.vue";
import TakeoverWizard from "@/components/clients/TakeoverWizard.vue";
import TierMappingTable from "@/components/clients/TierMappingTable.vue";
import { useClientVerification } from "@/composables/useClientVerification";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { applyClientTakeover, restoreClientTakeover } from "@/services/clientApi";
import { appState, reloadUserConfig, saveClientBinding, syncServiceState, toUserError } from "@/state/appState";
import {
  CLIENT_DEFAULT_TIER,
  CLIENT_PROVIDER_TYPE,
  normalizeClientBinding,
  resolveTierTarget,
} from "@/state/clientBindings";
import copyTextToClipboard from "copy-text-to-clipboard";
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRouter } from "vue-router";

const props = defineProps({
  clientId: { type: String, required: true },
  installed: { type: Boolean, default: false },
  autoOpenWizard: { type: Boolean, default: false },
});
const emit = defineEmits(["wizard-opened"]);

const router = useRouter();
const message = useMessage();

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", icon: "", relayPath: "" });
const providerTypeLabel = computed(() => (CLIENT_PROVIDER_TYPE[props.clientId] === "anthropic" ? "Anthropic" : "OpenAI 兼容"));

const binding = reactive(normalizeClientBinding(props.clientId, null));
const saving = ref(false);
const wizardVisible = ref(false);

// verification:换渠道后的显式连通性验证(不复用「最近一次中继请求时间戳」字段,理由见任务说明)。
const verification = useClientVerification(props.clientId, binding);

// syncFromState:后端权威值 → 本地编辑对象。保存失败/外部变更都回到这条路径。
function syncFromState() {
  Object.assign(binding, normalizeClientBinding(props.clientId, appState.clients?.[props.clientId]));
}

const compatibleProviders = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);

// currentEffectiveText:摘要条「当前生效」一行,展示默认档实际解析到的渠道+模型,
// 不点开任何东西就能确认现在指向谁(spec 方向二 §1.1)。
const currentEffectiveText = computed(() => {
  const target = resolveTierTarget(appState.providers, binding, CLIENT_DEFAULT_TIER[props.clientId]);
  if (!target) return "已接管 · 未能解析当前生效渠道";
  return `当前生效 · ${target.provider.displayName} / ${target.model.modelID}`;
});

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
    const result = await saveClientBinding(props.clientId, {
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
    wizardVisible.value = true;
    return;
  }
  if (!next) {
    if (saving.value) return;
    saving.value = true;
    verification.reset();
    try {
      await restoreClientTakeover(props.clientId);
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
    await applyClientTakeover(props.clientId);
    message.success("已开启接管并写入客户端配置");
  } catch (error) {
    await showModal({ title: "接管写入失败", content: toUserError(error), showCancel: false });
  }
}

async function handleSelectPrimary(providerId) {
  if (binding.primaryProviderId === providerId) return;
  binding.primaryProviderId = providerId;
  verification.reset();
  await persist("主 Provider 已切换,立即生效");
}

async function handleOverrideChange({ tier, target }) {
  verification.reset();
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

function goCreateProvider() {
  router.push({ path: "/model-editor", query: { index: "-1", type: CLIENT_PROVIDER_TYPE[props.clientId] } });
}

async function handleOpenInstallURL() {
  try {
    await Browser.OpenURL(meta.value.installURL);
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

function handleWizardDone() {
  syncFromState();
}

// 外部变更(托盘切换 / user-config:changed 广播)时,非保存中即跟随权威值。
watch(
  () => appState.clients?.[props.clientId],
  () => {
    if (!saving.value) syncFromState();
  },
  { deep: true },
);

// 详情面板随 selectedClientId 整体 remount(父级 ClientConfig.vue 用 :key 切换),
// onMounted 即代表「切到这个客户端」,不再需要额外监听 props.clientId 变化。
onMounted(async () => {
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  syncFromState();
  if (props.autoOpenWizard && !binding.enabled) {
    wizardVisible.value = true;
    emit("wizard-opened");
  }
});
</script>

<template>
  <div class="flex flex-col gap-4">
    <!-- 摘要条(sticky):不点开任何东西就能确认当前生效渠道 -->
    <section class="rounded-2xl sticky top-0 z-10 border border-hairline-strong bg-card p-4 shadow-card">
      <div class="flex items-center gap-3">
        <span :class="meta.icon" class="text-[18px]"></span>
        <h2 class="min-w-0 flex-1 truncate text-[16px] font-bold text-ink">{{ meta.name }}</h2>
        <Switch compact :enabled="binding.enabled" :busy="saving" label="接管" enabled-text="已接管" disabled-text="未接管" @change="handleToggleEnabled" />
      </div>
      <div class="mt-2 font-num text-[11.5px] font-bold tracking-[0.02em]" :class="binding.enabled ? 'text-accent-ink' : 'text-ink-3'">
        {{ binding.enabled ? currentEffectiveText : (installed ? "未接管 · 本机已检测到安装" : "未接管 · 本机未检测到安装") }}
      </div>
    </section>

    <TakeoverControls :client-id="clientId" />

    <!-- 未接管:单一 CTA,不重复展示接管说明(spec Phase0 §4 文案去重) -->
    <section v-if="!binding.enabled" class="rounded-lg border border-dashed border-hairline-strong bg-canvas p-6 text-center">
      <div class="text-[13px] font-bold text-ink">{{ installed ? `把 ${meta.name} 接入本地中继` : `请先安装 ${meta.name}` }}</div>
      <p class="mx-auto mt-1.5 max-w-[380px] text-[12px] leading-5 text-ink-2">流量经本地中继,切换 Provider 免重启热生效。</p>
      <Button v-if="installed" class="mt-4" variant="primary" :disabled="saving" @click="wizardVisible = true">开始接管 → 打开向导</Button>
      <button v-else type="button" class="mt-4 border border-hairline px-3 py-2 text-[11.5px] font-semibold text-ink-2 transition-colors hover:border-ink hover:text-ink" @click="handleOpenInstallURL">
        官方安装指引 ↗
      </button>
    </section>

    <!-- 已接管:主 Provider 快切 + 档位映射 + 次要设置 -->
    <template v-else>
      <section class="rounded-2xl border border-hairline-strong bg-card p-5 shadow-card">
        <div class="flex items-center justify-between gap-3">
          <h3 class="text-[14px] font-bold text-ink">主 Provider · 点卡即切</h3>
          <button
            type="button"
            class="border border-hairline px-2.5 py-1 text-[11px] font-semibold text-ink-2 transition-colors hover:border-ink hover:text-ink disabled:opacity-45"
            :disabled="verification.verifying.value || compatibleProviders.length === 0"
            @click="verification.verify"
          >
            {{ verification.verifying.value ? "验证中..." : "测试连通" }}
          </button>
        </div>
        <p class="mt-1 text-[11.5px] leading-5 text-ink-3">只列出协议兼容({{ providerTypeLabel }})的 Provider;点卡即切,热生效无需重启客户端。</p>
        <div v-if="compatibleProviders.length === 0" class="rounded-lg mt-4 flex flex-col items-start gap-3 border border-dashed border-hairline-strong bg-canvas p-4">
          <span class="text-[12.5px] text-ink-2">统一池里还没有{{ providerTypeLabel }}型 Provider。</span>
          <Button variant="primary" @click="goCreateProvider">去新增 Provider</Button>
        </div>
        <div v-else class="mt-4 grid grid-cols-1 gap-2.5">
          <button
            v-for="provider in compatibleProviders"
            :key="provider.id"
            type="button"
            class="flex items-center gap-3 border px-3.5 py-3 text-left transition-colors disabled:opacity-60"
            :class="provider.id === binding.primaryProviderId ? 'border-accent bg-accent-tint shadow-card' : 'border-hairline-strong bg-canvas hover:border-ink'"
            :disabled="saving"
            @click="handleSelectPrimary(provider.id)"
          >
            <span class="rounded-lg grid size-[30px] shrink-0 place-items-center border border-hairline bg-card"><span :class="meta.icon" class="text-[14px]"></span></span>
            <span class="min-w-0 flex-1">
              <span class="block truncate text-[13px] font-bold">{{ provider.displayName }}</span>
              <span class="block truncate font-num text-[10px] text-ink-3">{{ formatHost(provider.baseURL) }}</span>
            </span>
            <span v-if="provider.id === binding.primaryProviderId" class="icon-[mdi--check-circle] shrink-0 text-[15px] text-accent-ink"></span>
          </button>
        </div>
        <div v-if="verification.successSummary.value" class="rounded-lg mt-3 border border-accent bg-accent-tint px-3 py-2.5">
          <div class="text-[12px] font-bold text-accent-ink">链路验证通过</div>
          <div class="mt-1 font-num text-[11px] text-accent-ink">{{ verification.successSummary.value }}</div>
        </div>
        <div v-else-if="verification.verifyError.value" class="rounded-lg mt-3 border border-danger-edge bg-danger-surface px-3 py-2.5 text-[11.5px] leading-5 text-danger-ink">
          验证失败:{{ verification.verifyError.value }}(接管配置已写入,可稍后在详情页排查后重试)
        </div>
      </section>

      <section class="rounded-2xl border border-hairline-strong bg-card p-5 shadow-card">
        <h3 class="text-[14px] font-bold text-ink">档位映射</h3>
        <p class="mt-1 text-[11.5px] leading-5 text-ink-3">每档默认跟随主 Provider 按模型名自动匹配;覆写档带徽标,切换主 Provider 时保持不变。</p>
        <div class="mt-4">
          <TierMappingTable :client-id="clientId" :binding="binding" :providers="appState.providers" @change="handleOverrideChange" />
        </div>
      </section>

      <!-- 次要设置:视觉降级,抽成独立组件(spec 方向二 §3,详见本任务设计取舍说明第 6 条) -->
      <ClientSecondarySettings
        :client-id="clientId"
        :integrations="binding.integrations"
        :reasoning-effort="binding.reasoningEffort"
        :saving="saving"
        :relay-base-url="relayBaseURL"
        @integration-change="handleIntegrationChange"
        @reasoning-change="handleReasoningEffortChange"
        @copy-relay-url="handleCopyRelayURL"
      />
    </template>

    <TakeoverWizard v-model:visible="wizardVisible" :client-id="clientId" @done="handleWizardDone" />
  </div>
</template>
