import {
  BuildDiagnosticReport,
  ListRecentRequestSummaries,
  SaveDiagnosticReport,
} from "@bindings/cursor/internal/bridge/proxyservice.js";
import { logError, logSuccess, withApiLogging } from "@/services/clientApi";

// 诊断抽屉的三个后端调用。clientApi.js 已超过文件行数上限,新接口单独放在这里,日志格式与它一致。

// 状态筛选在 Go 侧的整个环形缓冲上做;摘要已脱敏,可走常规日志。
export function listRecentRequestSummaries(query) {
  const payload = { clientId: String(query?.clientId || ""), status: String(query?.status || "") };
  return withApiLogging("ListRecentRequestSummaries", payload, () => ListRecentRequestSummaries(payload));
}

// 诊断信息全文已在 Go 侧脱敏,但仍可能含项目路径与模型名:控制台只记 ID 与长度,不记全文。
export function buildDiagnosticReport(options) {
  const payload = { showHosts: Boolean(options?.showHosts) };
  return Promise.resolve()
    .then(() => BuildDiagnosticReport(payload))
    .then((report) => {
      logSuccess("BuildDiagnosticReport", payload, { id: report?.id, length: String(report?.text || "").length });
      return report;
    })
    .catch((error) => {
      logError("BuildDiagnosticReport", payload, error);
      throw error;
    });
}

// 保存框由 Go 侧弹出,写的是最近一次预览的那一份;用户取消时返回空串。
export function saveDiagnosticReport(reportId) {
  const payload = { reportId: String(reportId || "") };
  return withApiLogging("SaveDiagnosticReport", payload, () => SaveDiagnosticReport(payload));
}
