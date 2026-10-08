// 设置页「配置备份」:恢复点列表的规整与说明。字段与 Go 侧 client.ConfigRestorePoint 一致。

function asCount(value) {
  const count = Number(value);
  return Number.isInteger(count) && count > 0 ? count : 0;
}

// normalizeRestorePoints 丢掉没有 ID 的条目,按时间从新到旧排列。
export function normalizeRestorePoints(raw) {
  if (!Array.isArray(raw)) return [];
  return raw
    .filter((item) => typeof item?.id === "string" && item.id !== "")
    .map((item) => ({
      id: item.id,
      createdAtUnixMs: Number(item.createdAtUnixMs) || 0,
      providerCount: asCount(item.providerCount),
      loadable: item.loadable === true,
    }))
    .sort((left, right) => right.createdAtUnixMs - left.createdAtUnixMs);
}

// restorePointDetail 是列表里时间右侧的说明:能恢复的写渠道数,读不了的说明原因。
export function restorePointDetail(point) {
  if (!point?.loadable) return "无法读取，可能来自更新版本的 VibeOne";
  return `${point.providerCount} 个渠道`;
}
