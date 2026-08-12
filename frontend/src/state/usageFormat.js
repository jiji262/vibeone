const CAPTURE_LABELS = {
  session_only: "仅会话",
  request_inferred: "推断请求",
  request_reported: "已报告请求",
  transport_full: "完整传输",
};

function knownNumber(value) {
  return typeof value === "number" && Number.isFinite(value);
}

function dateMilliseconds(value) {
  if (value == null || value === 0) return Number.NaN;
  const date = value instanceof Date ? value : new Date(value);
  const milliseconds = date.getTime();
  return Number.isFinite(milliseconds) && milliseconds > 0 ? milliseconds : Number.NaN;
}

export function formatTokens(value) {
  if (!knownNumber(value)) return "—";
  const units = [[1e9, "B"], [1e6, "M"], [1e3, "K"]];
  const unit = units.find(([threshold]) => Math.abs(value) >= threshold);
  return unit ? `${(value / unit[0]).toFixed(2).replace(/\.00$/, "")}${unit[1]}` : String(Math.round(value));
}

export function formatBytes(value) {
  if (!knownNumber(value) || value < 0) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let amount = value;
  let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) {
    amount /= 1024;
    unit += 1;
  }
  const digits = unit === 0 || amount >= 10 ? 0 : 1;
  return `${amount.toFixed(digits).replace(/\.0$/, "")} ${units[unit]}`;
}

export function newestHealth(...items) {
  let selected = null;
  let selectedAt = Number.NEGATIVE_INFINITY;
  for (const item of items) {
    if (!item || typeof item !== "object") continue;
    const milliseconds = dateMilliseconds(item.generatedAt);
    const generatedAt = Number.isNaN(milliseconds) ? Number.NEGATIVE_INFINITY : milliseconds;
    if (selected === null || generatedAt >= selectedAt) [selected, selectedAt] = [item, generatedAt];
  }
  return selected;
}

export function isObservedAgentHealth(health) {
  return health?.agent?.running === true && health?.agent?.ipcConnected === true;
}

export function formatStorageLocation(value) {
  return value === "data/usage" ? value : "—";
}

export function formatMoney(value, currency = "USD") {
  if (!knownNumber(value)) return "—";
  return new Intl.NumberFormat("en-US", { style: "currency", currency, minimumFractionDigits: 2 }).format(value);
}

export function formatDuration(seconds) {
  if (!knownNumber(seconds)) return "—";
  const minutes = Math.max(0, Math.floor(seconds / 60));
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  const remainder = minutes % 60;
  if (days) return `${days}d ${hours}h`;
  return hours ? `${hours}h ${remainder}m` : `${remainder}m`;
}

export function formatPercent(value) {
  if (!knownNumber(value)) return "—";
  return `${(Math.max(0, Math.min(1, value)) * 100).toFixed(1).replace(/\.0$/, "")}%`;
}

export function coverageText(known, total) {
  if (!knownNumber(known) || !knownNumber(total) || total <= 0) return "—";
  return `${known}/${total} (${formatPercent(known / total)})`;
}

export function formatFreshness(timestamp, now = new Date()) {
  const then = dateMilliseconds(timestamp);
  const current = dateMilliseconds(now);
  if (Number.isNaN(then) || Number.isNaN(current)) return "—";
  const minutes = Math.max(0, Math.floor((current - then) / 60000));
  if (minutes < 1) return "刚刚";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours}h ago` : `${Math.floor(hours / 24)}d ago`;
}

export function captureLevelLabel(level) {
  return CAPTURE_LABELS[level] || "未知";
}
