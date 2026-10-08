// 诊断抽屉的筛选项与详情字段。筛选值与 Go 侧 RecentRequestQuery 的闭集一致
// (internal/client/diagnostics_recent.go),改一处必须同步另一处。
import { formatSummaryTime, requestClassLabel, requestOriginLabel, summaryChannelLabel } from "@/state/requestDiagnostics";

export const DIAGNOSTIC_CLIENT_OPTIONS = [
  { label: "全部工具", value: "" },
  { label: "Claude Code", value: "claude-code" },
  { label: "Codex", value: "codex" },
  { label: "Cursor", value: "cursor" },
];

export const DIAGNOSTIC_STATUS_OPTIONS = [
  { label: "全部状态", value: "" },
  { label: "4xx", value: "4xx" },
  { label: "5xx", value: "5xx" },
  { label: "其他", value: "other" },
];

const CLIENT_NAMES = Object.fromEntries(DIAGNOSTIC_CLIENT_OPTIONS.filter((item) => item.value).map((item) => [item.value, item.label]));

export function diagnosticClientName(clientId) {
  return CLIENT_NAMES[clientId] || clientId || "";
}

function durationText(value) {
  return value ? `${value} ms` : "";
}

// summaryDetailRows 按 Silk 详情弹窗的字段组织列出一条摘要;空字段不显示。
export function summaryDetailRows(summary, providers = [], modelAdapters = []) {
  if (!summary) return [];
  const channel = summaryChannelLabel(summary, providers, modelAdapters);
  const rows = [
    { label: "时间", value: formatSummaryTime(summary.at), mono: true },
    { label: "工具", value: diagnosticClientName(summary.client) },
    { label: "请求 ID", value: summary.requestId, mono: true },
    { label: "路由", value: summary.route, mono: true },
    { label: "状态码", value: summary.status ? String(summary.status) : "", mono: true },
    { label: "分类", value: requestClassLabel(summary.class) },
    { label: "来源", value: requestOriginLabel(summary.origin) },
    { label: "档位", value: summary.tier, mono: true },
    { label: "渠道", value: channel || summary.providerId || summary.channelId, mono: !channel },
    { label: "上游地址", value: summary.upstreamHost, mono: true },
    { label: "模型", value: summary.model, mono: true },
    { label: "首字节", value: durationText(summary.ttfbMs), mono: true },
    { label: "总耗时", value: durationText(summary.totalMs), mono: true },
    { label: "输出字节", value: summary.bytesOut ? String(summary.bytesOut) : "", mono: true },
    { label: "流式响应", value: summary.stream ? "是" : "" },
    { label: "清单外路径", value: summary.unknownPath, mono: true },
    { label: "错误", value: summary.error, mono: true },
  ];
  return rows.filter((row) => row.value);
}
