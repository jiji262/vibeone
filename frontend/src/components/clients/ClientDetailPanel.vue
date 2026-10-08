<script setup>
import { Browser } from "@wailsio/runtime";
import Button from "@/components/ui/Button.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import ClientSecondarySettings from "@/components/clients/ClientSecondarySettings.vue";
import ClientSummaryBar from "@/components/clients/ClientSummaryBar.vue";
import StepBlock from "@/components/clients/StepBlock.vue";
import TakeoverControls from "@/components/clients/TakeoverControls.vue";
import StepApply from "@/components/clients/steps/StepApply.vue";
import StepChannel from "@/components/clients/steps/StepChannel.vue";
import StepMapping from "@/components/clients/steps/StepMapping.vue";
import { useClientVerification } from "@/composables/useClientVerification";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { confirmTakeoverDisable, runTakeoverDisable, withRestoreSummary } from "@/composables/useTakeoverDisable";
import {
  STEP_APPLY,
  STEP_CHANNEL,
  STEP_MAPPING,
  useTakeoverStage,
} from "@/composables/useTakeoverStage";
import { applyClientTakeover } from "@/services/clientApi";
import { appState, reloadUserConfig, saveClientBinding, startService, syncServiceState, toUserError } from "@/state/appState";
import { CLIENT_DEFAULT_TIER, normalizeClientBinding } from "@/state/clientBindings";
import { takeoverPaused } from "@/state/uiClients";
import { computed, onMounted, reactive, ref, watch } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
  installed: { type: Boolean, default: false },
  autoOpenWizard: { type: Boolean, default: false },
});
const emit = defineEmits(["wizard-opened"]);

const message = useMessage();

const meta = computed(() => CLIENT_META[props.clientId] || { name: "", installURL: "" });
const binding = reactive(normalizeClientBinding(props.clientId, null));
const saving = ref(false);
const applyError = ref("");
// null = 跟随台阶推导;字符串 = 用户手动展开/收起过。
const manualStep = ref(null);
// 用户在 ② 点过「这些对应关系没问题」;已接管的客户端视为看过。
const mappingAcked = ref(false);
// 接管写盘的窗口期内先停掉漂移轮询:config 已说接管、live 文件还没改,
// 这个瞬间探测到的「配置被外部修改」是自己造成的假警报。
const applying = ref(false);

const stage = useTakeoverStage(() => props.clientId, binding, {
  providers: () => appState.providers,
  acked: () => mappingAcked.value || binding.enabled,
});
const verification = useClientVerification(props.clientId, binding);

const activeStep = computed(() => (manualStep.value === null ? stage.currentStep.value : manualStep.value));
const takeoverState = computed(() => appState.clientTakeoverStates?.[props.clientId] ?? null);
const live = computed(() => appState.relayRunning && binding.enabled);

const channelSummary = computed(() => {
  const provider = appState.providers.find((item) => item.id === binding.primaryProviderId);
  return provider ? `${provider.displayName} · ${provider.models.filter((model) => model.enabled).length} 个可用模型` : "还没选";
});
const mappingSummary = computed(() => {
  const overrides = stage.tierRows.value.filter((row) => row.overridden).length;
  const first = stage.tierRows.value.find((row) => row.tier === CLIENT_DEFAULT_TIER[props.clientId]);
  const head = first?.modelId ? `默认发往 ${first.modelId}` : "还没对上模型";
  return overrides > 0 ? `${head} · ${overrides} 档是你单独指定的` : head;
});
const applySummary = computed(() => {
  if (!binding.enabled) return "还没接管";
  // 与摘要条徽标同口径:服务停了配置已恢复,不能继续说「接管中」。
  if (takeoverPaused(binding, appState.serviceRunning)) return "已暂停（服务未运行）";
  return verification.successSummary.value ? `接管中 · ${verification.successSummary.value}` : "接管中 · 本次还没测过";
});

function syncFromState() {
  Object.assign(binding, normalizeClientBinding(props.clientId, appState.clients?.[props.clientId]));
}

// persist:所有编辑动作即改即存(点卡即切热生效);失败回滚到后端权威值。
async function persist(successText = "") {
  if (saving.value) {
    message.info("上一次改动还在保存，稍等一下再点");
    return false;
  }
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

function toggleStep(step) {
  manualStep.value = activeStep.value === step ? "" : step;
}

async function handleSelectPrimary(providerId) {
  if (binding.primaryProviderId === providerId) return;
  binding.primaryProviderId = providerId;
  verification.reset();
  if (!(await persist("主渠道已切换，立即生效"))) return;
  if (binding.enabled) await applyClientTakeover(props.clientId).catch(() => {});
  manualStep.value = null;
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
  await persist(target ? "这一档已改，立即生效" : "已恢复跟随主渠道");
}

async function handleIntegrationChange(key, next) {
  binding.integrations = { ...binding.integrations, [key]: next };
  await persist();
}

// 推理强度写在 Codex 的 config.toml 里,而 SaveUserConfig 不重放 clients.Apply。
// 只存不写盘的话,下一次漂移检测就会把这次修改判成「配置被外部修改」。
async function handleReasoningEffortChange(effort) {
  binding.reasoningEffort = effort;
  if (!(await persist())) return;
  if (!binding.enabled) return;
  try {
    await applyClientTakeover(props.clientId);
  } catch (error) {
    await showModal({
      title: "已保存，但没写进 Codex 配置",
      content: `${toUserError(error)}\n可以点上方「检测并修复」重试。`,
      showCancel: false,
    });
  }
}

// 开启接管走台阶 ③ 的主 CTA;摘要条的 Switch 只负责停用,一个状态一个入口。
async function handleApply() {
  applyError.value = "";
  binding.enabled = true;
  applying.value = true;
  try {
    if (!(await persist())) {
      binding.enabled = false;
      return;
    }
    await applyClientTakeover(props.clientId);
    // 客户端只在进程启动时读配置，不带上这句用户会在旧会话里试。
    message.success("已接管，重开一个终端会话后生效");
    manualStep.value = null;
    await verification.verify();
  } catch (error) {
    applyError.value = toUserError(error);
    await showModal({ title: "接管写入失败", content: applyError.value, showCancel: false });
  } finally {
    applying.value = false;
  }
}

async function handleDisable() {
  if (saving.value) return;
  const policy = await confirmTakeoverDisable(props.clientId, { // 有外部修改会被保留时变成三选一
    title: "停用接管",
    content: `将撤下 ${meta.value.name} 的接管配置，恢复成本次接管前的设置，你配置的渠道不再对它生效。`,
    confirmText: "停用并还原",
  });
  if (policy === null) return;
  saving.value = true;
  verification.reset();
  const hadSnapshot = Boolean(takeoverState.value?.snapshotCaptured); // 停服后快照已丢弃,停用只落盘开关
  try {
    const state = await runTakeoverDisable(props.clientId, policy);
    message.success(withRestoreSummary(hadSnapshot ? "已停用接管，原配置已还原" : "已停用接管", state?.lastRestore));
  } catch (error) {
    await showModal({ title: "还原失败", content: toUserError(error), showCancel: false });
  } finally {
    await reloadUserConfig().catch(() => {});
    syncFromState();
    saving.value = false;
  }
}

async function handleStartService() {
  const result = await startService();
  if (!result?.ok) {
    await showModal({ title: "启动失败", content: String(result?.error || "服务错误"), showCancel: false });
    return;
  }
  await syncServiceState().catch(() => {});
}

async function handleOpenInstallURL() {
  try {
    await Browser.OpenURL(meta.value.installURL);
  } catch (error) {
    await showModal({ title: "打开失败", content: toUserError(error), showCancel: false });
  }
}

// 外部变更(托盘切换 / user-config:changed 广播)时,非保存中即跟随权威值。
watch(() => appState.clients?.[props.clientId], () => {
  if (!saving.value) syncFromState();
}, { deep: true });

onMounted(async () => {
  await reloadUserConfig().catch(() => {});
  await syncServiceState().catch(() => {});
  syncFromState();
  if (props.autoOpenWizard) {
    manualStep.value = null;
    emit("wizard-opened");
  }
});
</script>

<template>
  <div class="flex flex-col gap-4">
    <ClientSummaryBar
      :client-id="clientId"
      :binding="binding"
      :installed="installed"
      :saving="saving"
      :step-index="stage.stepIndex.value"
      :takeover-state="takeoverState"
      @disable="handleDisable"
    />

    <TakeoverControls :client-id="clientId" :suspended="applying" />

    <section v-if="!installed && !binding.enabled" class="rounded-2xl border border-dashed border-hairline-strong bg-canvas p-6 text-center">
      <div class="text-[13.5px] font-semibold">请先安装 {{ meta.name }}</div>
      <Button class="mt-4" variant="secondary" @click="handleOpenInstallURL">官方安装指引 ↗</Button>
    </section>

    <template v-else>
      <StepBlock
        :index="1"
        title="选择渠道"
        :done="stage.channelDone.value"
        :expanded="activeStep === STEP_CHANNEL"
        :summary="channelSummary"
        @toggle="toggleStep(STEP_CHANNEL)"
      >
        <StepChannel
          :client-id="clientId"
          :providers="stage.compatibleProviders.value"
          :primary-provider-id="binding.primaryProviderId"
          :saving="saving"
          @select="handleSelectPrimary"
        />
      </StepBlock>

      <StepBlock
        :index="2"
        title="模型对应关系"
        :done="stage.mappingDone.value"
        :locked="stage.isLocked(STEP_MAPPING)"
        locked-hint="先选好渠道"
        :expanded="activeStep === STEP_MAPPING"
        :summary="mappingSummary"
        @toggle="toggleStep(STEP_MAPPING)"
      >
        <StepMapping
          :client-id="clientId"
          :binding="binding"
          :providers="appState.providers"
          :rows="stage.tierRows.value"
          :live="live"
          :saving="saving"
          :acked="mappingAcked || binding.enabled"
          @change="handleOverrideChange"
          @reasoning-change="handleReasoningEffortChange"
          @ack="mappingAcked = true"
        />
      </StepBlock>

      <StepBlock
        :index="3"
        title="接管并验证"
        :done="stage.applyDone.value"
        :locked="stage.isLocked(STEP_APPLY)"
        locked-hint="先确认对应关系"
        :expanded="activeStep === STEP_APPLY"
        :summary="applySummary"
        @toggle="toggleStep(STEP_APPLY)"
      >
        <StepApply
          :client-id="clientId"
          :enabled="binding.enabled"
          :busy="saving"
          :apply-error="applyError"
          :verifying="verification.verifying.value"
          :verify-summary="verification.successSummary.value"
          :verify-error="verification.verifyError.value"
          :codex-login-material="Boolean(takeoverState?.codexLoginMaterial)"
          @apply="handleApply"
          @verify="verification.verify"
          @start-service="handleStartService"
        />
      </StepBlock>

      <ClientSecondarySettings
        v-if="binding.enabled"
        :client-id="clientId"
        :integrations="binding.integrations"
        :saving="saving"
        @integration-change="handleIntegrationChange"
      />
    </template>
  </div>
</template>
