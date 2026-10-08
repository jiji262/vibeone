import { getCurrentInstance, onErrorCaptured, ref, watch } from "vue";
import { RouterView } from "vue-router";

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

// 页面根组件:出错组件与边界之间只隔着 RouterView(或直接是边界的 slot)。
function isPageRoot(exposed, boundary) {
  let parent = exposed?.$?.parent;
  while (parent && parent !== boundary && parent.type === RouterView) {
    parent = parent.parent;
  }
  return parent === boundary;
}

// useErrorBoundary:只有页面根组件自身 setup/render 出错才切到降级面板——这时页面本来就是一片空白。
// 更深的子组件出错时 Vue 只把出错的那个组件渲染成空,页面其余部分与抽屉里未保存的草稿照常可用,
// 数据到了还会自愈;换页反而丢掉整页,所以不接管。事件处理器、watcher 等错误同样不换页。
// 不拦截冒泡,错误照常交给 app.config.errorHandler 统一上报。
// resetKey 变化时复位;调用方只传路由路径,query 变化既不复位也不重挂载。
export function useErrorBoundary(resetKey) {
  const boundary = getCurrentInstance();
  const failed = ref(false);
  onErrorCaptured((_error, instance, info) => {
    if (isRenderPhaseError(info) && isPageRoot(instance, boundary)) {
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
