<script setup>
// 「客户端现在连着谁」这条建议条:接管前先把用户已有的第三方配置收进渠道池，
// 免得他为了接管重新抄一遍 Base URL 和 Key。没有可收录的东西时整条不渲染。
import Button from "@/components/ui/Button.vue";
import Input from "@/components/ui/Input.vue";
import { findPresetByBaseURL } from "@/data/providerPresets";
import { importClientProviderDraft } from "@/services/clientApi";
import { appState, discoverProviderModels, saveProviderAt, toUserError } from "@/state/appState";
import { CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { hostOf } from "@/state/tierMapping";
import { computed, onMounted, reactive, ref } from "vue";

const props = defineProps({
  clientId: { type: String, required: true },
});
const emit = defineEmits(["adopted"]);

const draft = ref(null);
const form = reactive({ displayName: "", baseURL: "", apiKey: "" });
const expanded = ref(false);
const importing = ref(false);
const importError = ref("");

const compatible = computed(() =>
  appState.providers.filter((provider) => provider.type === CLIENT_PROVIDER_TYPE[props.clientId]));

function normalizeURL(value) {
  return String(value || "").trim().replace(/\/+$/, "").toLowerCase();
}

const matched = computed(() => {
  const liveURL = normalizeURL(draft.value?.baseURL);
  if (!liveURL) return null;
  return compatible.value.find((provider) => normalizeURL(provider.baseURL) === liveURL) ?? null;
});

// 已指向本机说明之前接管过，不是「现有第三方配置」，没什么可收录的。
const pointsToLocal = computed(() => {
  const liveURL = normalizeURL(draft.value?.baseURL);
  return liveURL.includes("127.0.0.1") || liveURL.includes("localhost");
});

const visible = computed(() =>
  Boolean(draft.value?.found && draft.value?.baseURL) && !matched.value && !pointsToLocal.value);

const headline = computed(() => `检测到它现在连着 ${hostOf(draft.value?.baseURL)}`);
const canImport = computed(() => Boolean(form.baseURL.trim() && form.apiKey.trim()));

async function load() {
  try {
    const result = await importClientProviderDraft(props.clientId);
    draft.value = result && typeof result === "object" ? result : null;
  } catch (_error) {
    draft.value = null;
    return;
  }
  const preset = findPresetByBaseURL(draft.value?.baseURL || "");
  form.displayName = preset?.name || "";
  form.baseURL = String(draft.value?.baseURL || "").trim();
  form.apiKey = String(draft.value?.apiKey || "").trim();
}

// 收录 = 拉模型列表 → 全部启用入池 → 交给父级选成主渠道，用户随后可到模型页裁剪。
async function handleImport() {
  if (!canImport.value || importing.value) return;
  importing.value = true;
  importError.value = "";
  try {
    const payload = {
      displayName: form.displayName.trim() || "收录的渠道",
      type: CLIENT_PROVIDER_TYPE[props.clientId],
      baseURL: form.baseURL.trim(),
      apiKey: form.apiKey.trim(),
    };
    const discovery = await discoverProviderModels(payload);
    const models = (Array.isArray(discovery?.models) ? discovery.models : [])
      .map((option) => ({ modelID: option.id, displayName: option.displayName || option.id, enabled: true }));
    if (models.length === 0) {
      importError.value = "这个地址没返回可用模型，去模型页手动添加后再回来";
      return;
    }
    const result = await saveProviderAt(-1, { ...payload, models });
    if (!result.ok) {
      importError.value = result.error;
      return;
    }
    draft.value = null;
    if (result.provider?.id) emit("adopted", result.provider.id);
  } catch (error) {
    importError.value = toUserError(error);
  } finally {
    importing.value = false;
  }
}

onMounted(load);
</script>

<template>
  <div v-if="visible" class="rounded-xl border border-hairline-strong bg-well px-4 py-3">
    <div class="flex flex-wrap items-center gap-3">
      <span class="min-w-0 flex-1">
        <span class="block text-[13.5px] font-semibold">{{ headline }}</span>
        <span class="mt-0.5 block text-[12.5px] text-ink-3">收成渠道后其它客户端也能共用，不用再抄一遍 Key</span>
      </span>
      <Button variant="secondary" size="sm" @click="expanded = !expanded">
        {{ expanded ? "收起" : "收录成渠道" }}
      </Button>
    </div>

    <div v-if="expanded" class="mt-3 flex flex-col gap-2 border-t border-hairline pt-3">
      <label class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-2">显示名称</span>
        <Input v-model="form.displayName" placeholder="例如：我的中转站" />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-2">Base URL</span>
        <Input v-model="form.baseURL" />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-[12px] text-ink-2">API Key</span>
        <Input v-model="form.apiKey" type="password" allow-visibility-toggle autocomplete="off" />
      </label>
      <div v-if="importError" class="rounded-lg border border-danger-edge bg-danger-surface px-3 py-2 text-[12px] leading-5 text-danger-ink">
        {{ importError }}
      </div>
      <Button class="self-start" variant="primary" :disabled="!canImport || importing" @click="handleImport">
        {{ importing ? "正在拉取模型..." : "拉取模型并收录" }}
      </Button>
    </div>
  </div>
</template>
