import { ref } from "vue";
import { showModal } from "@/composables/useModal";
import { useMessage } from "@/composables/useMessage";
import { usageApi } from "@/services/usageApi.js";
import { toUserError } from "@/state/appState";

// useAnnualSave 存分享图或报告。文件名与位置由 Go 侧的系统保存框决定,用户取消时返回空串。
export function useAnnualSave(api = usageApi) {
  const message = useMessage();
  const saving = ref("");

  // makeContent 返回 { images, links },在按下按钮之后才执行:画报告要读页面,出错也走同一个失败提示。
  async function save({ kind, year, makeContent }) {
    if (saving.value) return;
    saving.value = kind;
    try {
      const path = await api.saveAnnualFile({ kind, year, ...await makeContent() });
      if (path) message.success(`已保存到 ${path}`);
    } catch (error) {
      await showModal({ title: "保存失败", content: toUserError(error), showCancel: false });
    } finally {
      saving.value = "";
    }
  }
  return { saving, save };
}
