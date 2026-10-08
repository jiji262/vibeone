import { onErrorCaptured, ref, watch } from "vue";

// Vue ErrorCodes:SETUP_FUNCTION=0、RENDER_FUNCTION=1。开发构建的 info 是可读名,生产构建是错误码链接。
const RENDER_PHASE_INFO = new Set([
  "setup function",
  "render function",
  "https://vuejs.org/error-reference/#runtime-0",
  "https://vuejs.org/error-reference/#runtime-1",
]);

export function isRenderPhaseError(info) {
  return RENDER_PHASE_INFO.has(info);
}

// useErrorBoundary:子树 setup/render 出错才切到降级面板;事件处理器、watcher 等错误不换页,
// 否则会打断正在编辑的抽屉。不拦截冒泡,错误照常交给 app.config.errorHandler 统一上报。
// resetKey 变化时复位;调用方只传路由路径,query 变化既不复位也不重挂载。
export function useErrorBoundary(resetKey) {
  const failed = ref(false);
  onErrorCaptured((_error, _instance, info) => {
    if (isRenderPhaseError(info)) {
      failed.value = true;
    }
  });
  watch(resetKey, () => {
    failed.value = false;
  });
  const retry = () => {
    failed.value = false;
  };
  return { failed, retry };
}
