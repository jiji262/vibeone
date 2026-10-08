import { dismissModelTestCostNotice, modelTestCostStorage } from "@/state/modelTestCost";
import { ref } from "vue";

// useModelTestCostConfirm：批量测速费用确认框的状态与结算（C20），组件只负责渲染。
// 只有勾了「不再提示」且选择继续时才记住；取消不记住。
export function useModelTestCostConfirm() {
  const visible = ref(false);
  const count = ref(0);
  const dontAskAgain = ref(false);
  let pending = null;

  function settle(confirmed) {
    visible.value = false;
    if (confirmed && dontAskAgain.value) dismissModelTestCostNotice(modelTestCostStorage());
    const resolve = pending;
    pending = null;
    resolve?.(confirmed);
  }

  // confirm：打开确认框，返回用户是否继续；上一次还没答又被调用时，上一次按取消结算。
  function confirm(total) {
    if (pending) settle(false);
    count.value = total;
    dontAskAgain.value = false;
    visible.value = true;
    return new Promise((resolve) => { pending = resolve; });
  }

  return { visible, count, dontAskAgain, confirm, settle };
}
