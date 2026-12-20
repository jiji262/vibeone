import { computed, onBeforeUnmount, watch } from "vue";
import { isUsageConverting } from "@/state/usageLegacyDatabase";

const POLL_INTERVAL_MS = 3000;

// useUsageConversion：旧用量库转换期间每 3 秒调一次 poll 重读健康状态，结束后调 onFinished 重新加载。
// 转换失败也算结束：那时健康状态带着真实原因，由页面自己的错误提示显示。
export function useUsageConversion({ health, poll, onFinished }) {
  const converting = computed(() => isUsageConverting(health()));
  let timer = null;
  function stop() {
    if (timer !== null) clearInterval(timer);
    timer = null;
  }
  watch(converting, (active, wasActive) => {
    stop();
    if (active) timer = setInterval(poll, POLL_INTERVAL_MS);
    else if (wasActive) onFinished();
  }, { immediate: true });
  onBeforeUnmount(stop);
  return converting;
}
