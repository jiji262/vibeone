// 接管台阶的进度判定:全部由权威数据现算,不存任何「向导专用」状态。
// 好处是中途离开再回来不需要断点续传——重进自动落回同一级台阶。
import { CLIENT_PROVIDER_TYPE } from "@/state/clientBindings";
import { resolveTierRows } from "@/state/tierMapping";
// toValue 而不是 unref:参数允许传 getter(() => props.clientId),unref 不会调用函数。
import { computed, toValue } from "vue";

export const STEP_CHANNEL = "channel";
export const STEP_MAPPING = "mapping";
export const STEP_APPLY = "apply";
export const STEP_ORDER = [STEP_CHANNEL, STEP_MAPPING, STEP_APPLY];

// sources = { providers, acked }。acked 表示「用户看过并确认过这套对应关系」——
// 没有它的话 ② 永远不会成为当前台阶:matchTierModel 关键词没命中也会回退到首个模型,
// 所以选完渠道的同一刻每档就都能解析,② 一出生就是完成态,而它恰恰是最该被读一遍的一屏。
export function useTakeoverStage(clientId, binding, sources) {
  const compatibleProviders = computed(() => {
    const wantType = CLIENT_PROVIDER_TYPE[toValue(clientId)];
    return (toValue(sources?.providers) || []).filter((provider) => provider.type === wantType);
  });

  const tierRows = computed(() =>
    resolveTierRows(toValue(sources?.providers), toValue(binding), toValue(clientId)));

  // ① 完成:选中的主渠道确实存在且协议匹配(渠道被删掉时自动退回这一级)。
  const channelDone = computed(() => {
    const primaryId = toValue(binding)?.primaryProviderId;
    return Boolean(primaryId && compatibleProviders.value.some((provider) => provider.id === primaryId));
  });

  // 每一档都能解析出真实模型——这是能不能往下走的硬条件。
  const mappingResolvable = computed(() =>
    channelDone.value && tierRows.value.length > 0 && tierRows.value.every((row) => row.provenance !== "missing"));

  // ② 完成 = 能解析 且 看过一遍。已接管的客户端视为看过,老用户回访不会被重新拦一次。
  const mappingDone = computed(() => mappingResolvable.value && Boolean(toValue(sources?.acked)));

  const applyDone = computed(() => Boolean(toValue(binding)?.enabled));

  const doneMap = computed(() => ({
    [STEP_CHANNEL]: channelDone.value,
    [STEP_MAPPING]: mappingDone.value,
    [STEP_APPLY]: applyDone.value,
  }));

  // 第一个没完成的台阶就是当前台阶;全部完成后停在「映射」——那是日常最高频的那一面。
  const currentStep = computed(() =>
    STEP_ORDER.find((step) => !doneMap.value[step]) ?? STEP_MAPPING);

  const stepIndex = computed(() => STEP_ORDER.indexOf(currentStep.value) + 1);

  function isLocked(step) {
    const index = STEP_ORDER.indexOf(step);
    return STEP_ORDER.slice(0, index).some((earlier) => !doneMap.value[earlier]);
  }

  return {
    compatibleProviders, tierRows, doneMap, currentStep, stepIndex, isLocked,
    channelDone, mappingDone, mappingResolvable, applyDone,
  };
}
