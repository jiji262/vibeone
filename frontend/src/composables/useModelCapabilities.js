import { resolveModelCapabilities } from "@/services/clientApi";
import { buildCapabilityMap, capabilityKey, capabilityQueries } from "@/state/modelCapabilities";
import { computed, onBeforeUnmount, shallowRef, watch } from "vue";

// 模型列表变化后等这么久再批量解析一次，连续增删模型时只发最后一次。
const RESOLVE_DEBOUNCE_MS = 200;

// useModelCapabilities 向 Go 批量要「留空时的自动值」（ResolveModelCapabilities，纯计算）。
// getEntries 返回 [{ type, modelID }]；查询按 type+modelID 去重，列表没变就不重发。
// 调用失败或结果对不上时保持空表，界面回落到改动前的「默认」。resolver 只给测试注入。
export function useModelCapabilities(getEntries, resolver = resolveModelCapabilities) {
  const views = shallowRef(new Map());
  const signature = computed(() => JSON.stringify(capabilityQueries(getEntries())));
  let timer = 0;
  let generation = 0;

  async function resolve(queries, current) {
    if (queries.length === 0) {
      views.value = new Map();
      return;
    }
    const results = await Promise.resolve().then(() => resolver(queries)).catch(() => null);
    if (current === generation && results) views.value = buildCapabilityMap(queries, results);
  }

  watch(signature, (text) => {
    clearTimeout(timer);
    generation += 1;
    const current = generation;
    timer = setTimeout(() => resolve(JSON.parse(text), current), RESOLVE_DEBOUNCE_MS);
  }, { immediate: true });

  onBeforeUnmount(() => {
    clearTimeout(timer);
    generation += 1;
  });

  return {
    limitsFor: (type, modelID) => views.value.get(capabilityKey(type, modelID)) || null,
  };
}
