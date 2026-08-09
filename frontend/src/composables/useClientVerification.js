// 换渠道后的连通性验证:复用 TakeoverWizard.handleApply 同一套「默认档解析 →
// 构造测试用 adapter → runModelAdapterTest 真实流式请求」链路,不用「最近一次
// 中继请求时间戳」这类按客户端粒度记录、请求 503 也会触发的字段来断言生效。
import { appState, formatDuration, normalizeModelAdapter, runModelAdapterTest, toUserError } from "@/state/appState";
import { CLIENT_DEFAULT_TIER, resolveTierTarget } from "@/state/clientBindings";
import { computed, ref } from "vue";

export function useClientVerification(clientId, binding) {
  const verifying = ref(false);
  const verifyResult = ref(null);
  const verifyError = ref("");

  function buildVerificationAdapter() {
    const target = resolveTierTarget(appState.providers, binding, CLIENT_DEFAULT_TIER[clientId]);
    if (!target) return null;
    return normalizeModelAdapter({
      ...target.model,
      id: "",
      type: target.provider.type,
      baseURL: target.provider.baseURL,
      apiKey: target.provider.apiKey,
      customHeadersEnabled: target.provider.customHeadersEnabled,
      customHeadersJSON: target.provider.customHeadersJSON,
    });
  }

  async function verify() {
    if (verifying.value) return;
    const adapter = buildVerificationAdapter();
    if (!adapter) {
      verifyResult.value = null;
      verifyError.value = "默认档位未能解析到模型,请检查主 Provider 的启用模型。";
      return;
    }
    verifying.value = true;
    verifyError.value = "";
    verifyResult.value = null;
    try {
      const result = await runModelAdapterTest(adapter);
      verifyResult.value = result;
      if (result?.status !== "success") verifyError.value = result?.error || "验证请求未成功";
    } catch (error) {
      verifyError.value = toUserError(error);
    } finally {
      verifying.value = false;
    }
  }

  function reset() {
    verifyResult.value = null;
    verifyError.value = "";
  }

  const successSummary = computed(() => {
    const result = verifyResult.value;
    if (!result || result.status !== "success") return "";
    return `首字 ${formatDuration(result.firstTextTokenMS)} · ${Math.round(result.tokensPerSecond)} t/s`;
  });

  return { verifying, verifyResult, verifyError, successSummary, verify, reset };
}
