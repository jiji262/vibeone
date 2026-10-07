// 客户端界面状态派生的纯函数层(导航列/详情页/页头统计共用)。
// 刻意零依赖(不 import vue/wails/appState),可被 node --test 直接单测;
// 与 state/clientBindings.js 同规则:UI 展示语义变化只改这里,不散落进各组件。

// clientDrifted:仅当客户端已启用接管且引擎探测到漂移时为真。
export function clientDrifted(binding, takeoverState) {
  return Boolean(binding?.enabled && takeoverState?.drift);
}

// clientSnapshotBroken:快照 manifest 损坏,自动修复不可用;与 enabled 无关
// (禁用后若仍有接管残留,快照记录仍可能是坏的)。
export function clientSnapshotBroken(takeoverState) {
  return Boolean(takeoverState?.snapshotBroken);
}

// clientStatusTone:四态色阶,优先级 快照损坏(danger) > 漂移(warn) > 健康(ok) > 未接管(idle)。
// 「服务未运行」不在此处理:它是全局态,由页头横幅单独呈现,不再逐客户端标红
// (spec Phase0 第 3 条)。
export function clientStatusTone(binding, takeoverState) {
  if (!binding?.enabled) return "idle";
  if (clientSnapshotBroken(takeoverState)) return "danger";
  if (clientDrifted(binding, takeoverState)) return "warn";
  return "ok";
}

// clientStatusText:与 clientStatusTone 四态一一对应的展示文案。
export function clientStatusText(binding, installed, takeoverState) {
  if (!binding?.enabled) return installed ? "可接管" : "未检测到本机安装";
  if (clientSnapshotBroken(takeoverState)) return "快照记录已损坏";
  if (clientDrifted(binding, takeoverState)) return "配置被外部修改";
  return "接管中";
}

// driftFieldsText:漂移横幅里「被改动的项」。引擎用 config.toml 标出文件缺失或无法解析(无从逐项比对)。
export function driftFieldsText(takeoverState) {
  const fields = Array.isArray(takeoverState?.driftFields) ? takeoverState.driftFields : [];
  return fields.map((field) => (field === "config.toml" ? "config.toml（缺失或无法解析）" : field)).join(", ");
}

// formatActivityText:与原 ClientConfig.vue 的 activityText 同规则,原样迁移。
export function formatActivityText(lastRelayRequestUnix, nowUnix) {
  const last = Number(lastRelayRequestUnix || 0);
  if (!last) return "暂无请求";
  const seconds = Math.max(0, Number(nowUnix || 0) - last);
  if (seconds < 60) return `最近请求 ${seconds} 秒前`;
  if (seconds < 3600) return `最近请求 ${Math.floor(seconds / 60)} 分钟前`;
  return `最近请求 ${Math.floor(seconds / 3600)} 小时前`;
}

// computeHeaderStats:页头「N 个客户端 · M 个已接管 · K 个待处理」统计口径。
// managedCount 严格等于 enabled===true 的绑定数;pendingCount 为其余全部
// (含未检测到安装的客户端),口径与「接管」这个唯一权威字段直接对应,不引入新语义。
export function computeHeaderStats(clientIds, clientsById) {
  const ids = Array.isArray(clientIds) ? clientIds : [];
  const managedCount = ids.filter((id) => Boolean(clientsById?.[id]?.enabled)).length;
  return { managedCount, pendingCount: ids.length - managedCount, totalCount: ids.length };
}
