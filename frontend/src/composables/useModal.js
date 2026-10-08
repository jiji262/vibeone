import { reactive } from "vue";

export const modalState = reactive({
  visible: false,
  title: "提示",
  content: "",
  kicker: "需要确认",
  confirmText: "确定",
  cancelText: "取消",
  showCancel: true,
  danger: false,
  confirmDisabled: false,
  // extraText 非空时多一个按钮,点它 resolve("extra");默认不渲染,旧弹窗不受影响。
  extraText: "",
  _resolve: null,
});

/**
 * 显示确认弹窗，返回 Promise<boolean>
 * @param {Object} options - { title, content, extraText? }
 * @returns {Promise<boolean|"extra">} - true=确定, false=取消, "extra"=第三个按钮(仅传了 extraText 时)
 */
export function showModal(options = {}) {
  return new Promise((resolve) => {
    modalState.visible = true;
    modalState.title = options.title ?? "提示";
    modalState.content = options.content ?? "";
    modalState.confirmText = options.confirmText ?? "确定";
    modalState.cancelText = options.cancelText ?? "取消";
    modalState.kicker = options.kicker ?? "需要确认";
    modalState.showCancel = options.showCancel ?? true;
    modalState.danger = options.danger ?? false;
    modalState.confirmDisabled = options.confirmDisabled ?? false;
    modalState.extraText = options.extraText ?? "";
    modalState._resolve = resolve;
  });
}

export function resolveModal(ok) {
  modalState.visible = false;
  const resolve = modalState._resolve;
  modalState._resolve = null;
  resolve?.(ok);
}
