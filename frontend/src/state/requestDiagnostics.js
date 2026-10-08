// 请求诊断摘要的界面映射。分类与来源闭集只在 Go 的 internal/reqdiag/class.go 定义,
// tests/reqdiagClasses.test.mjs 读 Go 常量逐项比对,两边改一处必须同步另一处。

export const REQUEST_CLASS_LABELS = {
  ok: "成功",
  client_cancelled: "客户端已取消",
  route_missing: "未接管或渠道不可用",
  request_rejected: "本机中继不支持该请求",
  request_invalid: "请求无效",
  body_too_large: "请求体过大",
  convert_failed: "协议转换失败",
  auth_invalid: "鉴权失败",
  permission_or_policy: "无权限或被策略拒绝",
  not_found: "地址或模型不存在",
  rate_limited: "限流或额度不足",
  overloaded: "上游过载",
  upstream_error: "上游出错",
  connect_failed: "连不上上游",
  idle_timeout: "上游长时间无响应",
  stream_interrupted: "响应中途断开",
  internal: "内部错误",
  unknown: "未知错误",
};

export const REQUEST_ORIGIN_LABELS = {
  upstream: "上游",
  vibeone: "VibeOne",
  client: "客户端",
};

// requestClassLabel 返回分类文案;闭集外的值原样显示,不吞掉信息。
export function requestClassLabel(cls) {
  return REQUEST_CLASS_LABELS[cls] || cls || "";
}

export function requestOriginLabel(origin) {
  return REQUEST_ORIGIN_LABELS[origin] || origin || "";
}

// summaryChannelLabel 按 relay 的 Provider ID 或 Cursor 的渠道 ID 反查配置里的显示名;查不到返回空串。
export function summaryChannelLabel(summary, providers = [], modelAdapters = []) {
  const providerId = summary?.providerId || "";
  const channelId = summary?.channelId || "";
  if (providerId) {
    const provider = providers.find((item) => item?.id === providerId);
    if (provider?.displayName) return provider.displayName;
  }
  if (channelId) {
    const adapter = modelAdapters.find((item) => item?.id === channelId);
    if (adapter?.displayName) return adapter.displayName;
  }
  return "";
}

function pad2(value) {
  return String(value).padStart(2, "0");
}

// formatSummaryTime 把 RFC3339 时间格式化为本地「月-日 时:分:秒」;非法时间返回空串。
export function formatSummaryTime(at) {
  const date = new Date(at);
  if (!at || Number.isNaN(date.getTime())) return "";
  const day = `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`;
  return `${day} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`;
}
