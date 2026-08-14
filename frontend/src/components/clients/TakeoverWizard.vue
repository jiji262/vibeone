<script setup>
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import Select from "@/components/ui/Select.vue";
import { CLIENT_META } from "@/components/clients/clientMeta";
import { findPresetByBaseURL } from "@/data/providerPresets";
import { applyClientTakeover, detectClientDrift, importClientProviderDraft } from "@/services/clientApi";
import {
  appState,
  discoverProviderModels,
  formatDuration,
  normalizeModelAdapter,
  runModelAdapterTest,
  saveClientBinding,
  saveProviderAt,
  toUserError,
} from "@/state/appState";
import {
  CLIENT_DEFAULT_TIER,
  CLIENT_PROVIDER_TYPE,
  CLIENT_TIERS,
  normalizeClientBinding,
  resolveTierTarget,
  tierAlias,
} from "@/state/clientBindings";
import { computed, reactive, ref, watch } from "vue";

const props = defineProps({
  visible: { type: Boolean, default: false },
  clientId: { type: String, required: true },
});
const emit = defineEmits(["update:visible", "done"]);

const step = ref(1);
// liveDraft 是 Plan 2 的 ClientProviderDraft(clientId/found/providerType/baseURL/apiKey);
// engineState 是 ClientTakeoverState,向导只消费其 codexLoginMaterial(OAuth 警示)。
const liveDraft = ref(null);
const engineState = ref(null);
const liveError = ref("");
const importDraft = reactive({ displayName: "", baseURL: "", apiKey: "" });
const importing = ref(false);
const importError = ref("");
const primaryProviderId = ref("");
const applying = ref(false);
const applied = ref(false);
const applyError = ref("");
const testResult = ref(null);
const testError = ref("");

const meta = computed(() => CLIENT_META[props.clientId] || { name: "" });
const compatible = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]),
);
const providerOptions = computed(() =>
  compatible.value.map((provider) => ({ label: provider.displayName, value: provider.id })),
);

// previewBinding:在既有绑定基础上叠加向导选择,档位覆写保持不变。
const previewBinding = computed(() =>
  normalizeClientBinding(props.clientId, {
    ...appState.clients?.[props.clientId],
    enabled: true,
    primaryProviderId: primaryProviderId.value,
  }),
);
const mappingRows = computed(() =>
  (CLIENT_TIERS[props.clientId] || []).map((tier) => {
    const target = resolveTierTarget(appState.providers, previewBinding.value, tier);
    return {
      tier,
      alias: tierAlias(tier),
      modelId: target?.model?.modelID || "未解析",
      providerName: target?.provider?.displayName || "",
    };
  }),
);

function normalizeURLText(value) {
  return String(value || "").trim().replace(/\/+$/, "").toLowerCase();
}

// matchedProvider:live 草稿的 BaseURL 与统一池中某兼容 Provider 相同即命中(spec §3.3-1)。
const matchedProvider = computed(() => {
  const liveURL = normalizeURLText(liveDraft.value?.baseURL);
  if (!liveURL) return null;
  return compatible.value.find((provider) => normalizeURLText(provider.baseURL) === liveURL) ?? null;
});

// live 配置已指向本地地址(此前接管残留)→ 不提供收录。
const liveIsLocal = computed(() => {
  const liveURL = normalizeURLText(liveDraft.value?.baseURL);
  return liveURL.includes("127.0.0.1") || liveURL.includes("localhost");
});

// found=false(客户端无现成第三方配置)时 baseURL 为空,自然落到「直接进入下一步」分支。
const showImportCard = computed(() =>
  Boolean(liveDraft.value?.found && liveDraft.value?.baseURL) && !matchedProvider.value && !liveIsLocal.value,
);
const canImport = computed(() => Boolean(importDraft.baseURL.trim() && importDraft.apiKey.trim()));
// OAuth 警示读引擎状态 DTO 的 codexLoginMaterial(跨计划契约第 4 条),草稿 DTO 无此字段。
const showOAuthWarning = computed(() => Boolean(engineState.value?.codexLoginMaterial));

async function loadLiveConfig() {
  liveError.value = "";
  liveDraft.value = null;
  engineState.value = null;
  try {
    const result = await importClientProviderDraft(props.clientId);
    liveDraft.value = result && typeof result === "object" ? result : null;
  } catch (error) {
    liveError.value = toUserError(error);
  }
  try {
    engineState.value = await detectClientDrift(props.clientId);
  } catch (_error) {
    // 状态探测失败只影响 OAuth 提示,不阻塞向导。
  }
  const preset = findPresetByBaseURL(liveDraft.value?.baseURL || "");
  importDraft.displayName = preset?.name || "";
  importDraft.baseURL = String(liveDraft.value?.baseURL || "").trim();
  importDraft.apiKey = String(liveDraft.value?.apiKey || "").trim();
  if (matchedProvider.value) {
    primaryProviderId.value = matchedProvider.value.id;
  } else if (compatible.value.length > 0) {
    primaryProviderId.value = compatible.value[0].id;
  } else {
    primaryProviderId.value = "";
  }
}

// handleImport:拉取模型列表 → 全部启用入池 → 预选为主 Provider(用户可到 02 页再裁剪)。
async function handleImport() {
  if (!canImport.value || importing.value) return;
  importing.value = true;
  importError.value = "";
  try {
    const draft = {
      displayName: importDraft.displayName.trim() || "收录的 Provider",
      type: CLIENT_PROVIDER_TYPE[props.clientId],
      baseURL: importDraft.baseURL.trim(),
      apiKey: importDraft.apiKey.trim(),
    };
    const discovery = await discoverProviderModels(draft);
    const models = (Array.isArray(discovery?.models) ? discovery.models : [])
      .map((option) => ({ modelID: option.id, displayName: option.displayName || option.id, enabled: true }));
    if (models.length === 0) {
      importError.value = "未发现可用模型;请到「模型接入」手工添加模型后再回到本向导。";
      return;
    }
    const result = await saveProviderAt(-1, { ...draft, models });
    if (!result.ok) {
      importError.value = result.error;
      return;
    }
    if (result.provider?.id) primaryProviderId.value = result.provider.id;
    step.value = 2;
  } catch (error) {
    importError.value = toUserError(error);
  } finally {
    importing.value = false;
  }
}

// handleApply:保存启用绑定 → 引擎写盘(快照/备份/原子写在引擎内)→ 真实流式验证。
async function handleApply() {
  if (applying.value || !primaryProviderId.value) return;
  applying.value = true;
  applyError.value = "";
  testError.value = "";
  testResult.value = null;
  try {
    const saved = await saveClientBinding(props.clientId, { ...previewBinding.value });
    if (!saved.ok) {
      applyError.value = saved.error;
      return;
    }
    await applyClientTakeover(props.clientId);
    applied.value = true;
    const target = resolveTierTarget(appState.providers, previewBinding.value, CLIENT_DEFAULT_TIER[props.clientId]);
    if (!target) {
      testError.value = "默认档位未能解析到模型,请检查主 Provider 的启用模型。";
      return;
    }
    const adapter = normalizeModelAdapter({
      ...target.model,
      id: "",
      type: target.provider.type,
      baseURL: target.provider.baseURL,
      apiKey: target.provider.apiKey,
      customHeadersEnabled: target.provider.customHeadersEnabled,
      customHeadersJSON: target.provider.customHeadersJSON,
    });
    const result = await runModelAdapterTest(adapter);
    testResult.value = result;
    if (result?.status !== "success") {
      testError.value = result?.error || "验证请求未成功";
    }
  } catch (error) {
    applyError.value = toUserError(error);
  } finally {
    applying.value = false;
  }
}

function close(done = false) {
  emit("update:visible", false);
  if (done) emit("done");
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return;
    step.value = 1;
    applied.value = false;
    applyError.value = "";
    testError.value = "";
    testResult.value = null;
    importError.value = "";
    void loadLiveConfig();
  },
);
</script>

<template>
  <Teleport to="body">
    <div v-if="visible" class="fixed inset-0 z-[10000] flex items-center justify-center p-6" style="background: var(--atr-scrim)">
      <div class="rounded-3xl flex max-h-full w-[560px] flex-col overflow-y-auto border border-hairline-strong bg-card p-5 shadow-modal">
        <div class="flex items-start justify-between gap-3">
          <div>
            <div class="font-num text-[9px] font-semibold tracking-[0.22em] text-ink-3">TAKEOVER · {{ meta.name }}</div>
            <h2 class="mt-1 text-[16px] font-bold text-ink">首次接管向导</h2>
          </div>
          <span class="font-num text-[10px] font-bold text-ink-3">STEP {{ step }} / 3</span>
        </div>

        <!-- 第 1 步:收录现有配置 -->
        <div v-if="step === 1" class="mt-4 flex flex-col gap-3">
          <div v-if="showOAuthWarning" class="rounded-lg border border-warn bg-warn-tint px-3 py-2 text-[11.5px] leading-5 text-warn-ink">
            检测到官方 OAuth 登录材料:登录态将随原始快照保存,停用接管时可完整找回。
          </div>
          <div v-if="liveError" class="rounded-lg border border-hairline bg-canvas px-3 py-2 text-[11.5px] leading-5 text-ink-2">
            未能读取客户端现有配置({{ liveError }}),可直接进入下一步。
          </div>
          <div v-else-if="liveIsLocal" class="rounded-lg border border-hairline bg-canvas px-3 py-2 text-[11.5px] leading-5 text-ink-2">
            客户端当前已指向本地地址(可能是此前接管残留),无需收录,直接进入下一步。
          </div>
          <div v-else-if="matchedProvider" class="rounded-lg border border-accent bg-accent-tint px-3 py-2 text-[11.5px] leading-5 text-accent-ink">
            现有配置与统一池中「{{ matchedProvider.displayName }}」一致,已预选为主 Provider。
          </div>
          <div v-else-if="showImportCard" class="rounded-lg border border-hairline-strong bg-canvas p-3">
            <div class="text-[12.5px] font-bold text-ink">检测到现有第三方配置,一键收录为新 Provider</div>
            <div class="mt-2 flex flex-col gap-2">
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-2">显示名称</span><input v-model="importDraft.displayName" class="rounded-lg h-9 border border-hairline-strong bg-card px-3 text-xs outline-none transition-colors focus:border-accent" placeholder="例如:某中转站" /></label>
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-2">Base URL</span><input v-model="importDraft.baseURL" class="rounded-lg h-9 border border-hairline-strong bg-card px-3 font-num text-xs outline-none transition-colors focus:border-accent" /></label>
              <label class="flex flex-col gap-1"><span class="text-[11px] text-ink-2">API Key</span><Input v-model="importDraft.apiKey" type="password" allow-visibility-toggle autocomplete="off" /></label>
            </div>
            <div v-if="importError" class="rounded-lg mt-2 border border-danger-edge bg-danger-surface px-3 py-2 text-[11px] leading-5 text-danger-ink">{{ importError }}</div>
            <Button class="mt-3" variant="primary" :disabled="!canImport || importing" @click="handleImport">
              {{ importing ? "正在拉取模型..." : "拉取模型并收录" }}
            </Button>
          </div>
          <div v-else class="rounded-lg border border-hairline bg-canvas px-3 py-2 text-[11.5px] leading-5 text-ink-2">
            客户端没有现成的第三方配置,直接进入下一步选择主 Provider。
          </div>
          <div class="mt-1 flex justify-end gap-2">
            <Button variant="default" @click="close()">取消</Button>
            <Button variant="primary" @click="step = 2">下一步</Button>
          </div>
        </div>

        <!-- 第 2 步:主 Provider 与档位映射 -->
        <div v-if="step === 2" class="mt-4 flex flex-col gap-3">
          <label class="flex flex-col gap-1.5">
            <span class="text-[12.5px] font-semibold text-ink-2">主 Provider</span>
            <Select v-model="primaryProviderId" :options="providerOptions" placeholder="选择主 Provider" />
          </label>
          <div v-if="compatible.length === 0" class="rounded-lg border border-danger-edge bg-danger-surface px-3 py-2 text-[11.5px] leading-5 text-danger-ink">
            统一池里还没有协议兼容的 Provider,请先回上一步收录,或到「模型接入」新增。
          </div>
          <div v-else class="rounded-lg border border-hairline bg-canvas p-3">
            <div class="font-num text-[10px] font-bold tracking-[0.16em] text-ink-3">档位映射预览</div>
            <div v-for="row in mappingRows" :key="row.tier" class="mt-2 flex items-center gap-2 font-num text-[11px]">
              <span class="w-[132px] shrink-0 font-bold text-ink">{{ row.alias }}</span>
              <span class="text-ink-3">→</span>
              <span class="min-w-0 flex-1 truncate text-ink-2" :title="row.providerName">{{ row.modelId }}</span>
            </div>
          </div>
          <div class="mt-1 flex justify-between gap-2">
            <Button variant="default" @click="step = 1">上一步</Button>
            <Button variant="primary" :disabled="!primaryProviderId" @click="step = 3">下一步</Button>
          </div>
        </div>

        <!-- 第 3 步:应用并验证 -->
        <div v-if="step === 3" class="mt-4 flex flex-col gap-3">
          <div class="rounded-lg border border-hairline bg-canvas px-3 py-2 text-[11.5px] leading-5 text-ink-2">
            将写入接管配置(接管前配置已快照,可随时恢复),并自动发送一条真实流式请求验证链路。
          </div>
          <div v-if="applyError" class="rounded-lg border border-danger-edge bg-danger-surface px-3 py-2 text-[11.5px] leading-5 text-danger-ink">{{ applyError }}</div>
          <div v-if="testResult && testResult.status === 'success'" class="rounded-lg border border-accent bg-accent-tint px-3 py-2.5">
            <div class="text-[12px] font-bold text-accent-ink">链路验证通过</div>
            <div class="mt-1 font-num text-[11px] text-accent-ink">首字 {{ formatDuration(testResult.firstTextTokenMS) }} · {{ Math.round(testResult.tokensPerSecond) }} t/s</div>
            <div class="mt-0.5 text-[11px] text-accent-ink">回包摘要:{{ testResult.summaryText }}</div>
          </div>
          <div v-else-if="testError" class="rounded-lg border border-danger-edge bg-danger-surface px-3 py-2 text-[11.5px] leading-5 text-danger-ink">
            验证失败:{{ testError }}(接管配置已写入,可稍后在详情页排查后重试)
          </div>
          <div class="mt-1 flex justify-between gap-2">
            <Button variant="default" :disabled="applying" @click="step = 2">上一步</Button>
            <div class="flex gap-2">
              <Button v-if="!applied" variant="primary" :disabled="applying" @click="handleApply">{{ applying ? "应用中..." : "应用并验证" }}</Button>
              <Button v-else-if="testError" variant="default" :disabled="applying" @click="handleApply">重试验证</Button>
              <Button v-if="applied" variant="primary" :disabled="applying" @click="close(true)">完成</Button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
