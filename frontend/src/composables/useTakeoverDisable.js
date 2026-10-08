import { showModal } from "@/composables/useModal";
import {
  previewClientRestore,
  restoreClientTakeover,
  restoreClientTakeoverWithPolicy,
} from "@/services/clientApi";
import { chooseRestorePolicy, runRestore } from "@/state/restoreChoice";

// 停用成功提示(按这次是否真的恢复了、接上恢复摘要),与本文件的两步一起用。
export { disableDoneText } from "@/state/restoreChoice";

// confirmTakeoverDisable:停用接管前的确认。接管期间有外部修改会被保留时给三选一,
// 否则就是 baseOptions 原样的确认框。返回 null(取消)、""(默认策略)或 "snapshot"。
export function confirmTakeoverDisable(clientId, baseOptions) {
  return chooseRestorePolicy({ clientId, preview: () => previewClientRestore(clientId), confirm: showModal }, baseOptions);
}

// runTakeoverDisable:按选定策略停用接管,返回带 lastRestore 摘要的接管状态。
export function runTakeoverDisable(clientId, policy) {
  return runRestore({ restore: restoreClientTakeover, restoreWithPolicy: restoreClientTakeoverWithPolicy }, clientId, policy);
}
