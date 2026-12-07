// 跨页面共享的实时扫描进度缓存:MainLayout 从启动起就监听 usage:scan-progress,
// 把活跃来源的最新事件留在这里,UsageLocal 挂载时立即恢复,不必等下一条节流事件。
// 相对路径且不依赖 Vue/Wails,node --test 可直接单测。

const SCAN_SOURCES = new Set(["claude", "claude-code", "codex", "relay", "otel", "vibeone-legacy"]);
const TERMINAL_STATUSES = new Set(["complete", "failed", "skipped"]);

let entries = Object.create(null);
let latestCursor = null;

function canonicalCursor(value) {
  if (typeof value === "bigint") return value >= 0n ? value.toString() : null;
  if (typeof value === "number") return Number.isSafeInteger(value) && value >= 0 ? String(value) : null;
  if (typeof value !== "string" || !/^(0|[1-9]\d*)$/.test(value)) return null;
  return value;
}

function staleCursor(current, next) {
  return next !== null && current !== null && BigInt(next) <= BigInt(current);
}

export function recordLiveScanProgress(payload = {}) {
  const sourceID = typeof payload?.sourceID === "string" ? payload.sourceID.trim() : "";
  if (!SCAN_SOURCES.has(sourceID)) return;
  const cursor = canonicalCursor(payload?.eventCursor);
  if (cursor !== null && staleCursor(latestCursor, cursor)) return;
  if (cursor !== null) latestCursor = cursor;

  const total = Number.isFinite(payload.total) ? payload.total : 0;
  const completed = Number.isFinite(payload.completed) ? payload.completed : 0;
  const status = typeof payload.status === "string" ? payload.status : "";
  const phase = typeof payload.phase === "string" ? payload.phase : "";
  if (!(total > 0) || completed >= total || TERMINAL_STATUSES.has(status) || TERMINAL_STATUSES.has(phase)) {
    delete entries[sourceID];
    return;
  }

  entries[sourceID] = {
    sourceID,
    phase,
    completed,
    prepared: Number.isFinite(payload.prepared) ? payload.prepared : 0,
    total,
    imported: Number.isFinite(payload.imported) ? payload.imported : 0,
    pendingWork: payload.pendingWork === true,
    lastError: typeof payload.lastError === "string" ? payload.lastError : "",
    eventCursor: cursor,
  };
}

export function getLiveScanProgress() {
  const list = Object.values(entries).map((item) => ({ ...item }));
  list.sort((left, right) => {
    if (left.eventCursor === null && right.eventCursor === null) return 0;
    if (left.eventCursor === null) return -1;
    if (right.eventCursor === null) return 1;
    const diff = BigInt(left.eventCursor) - BigInt(right.eventCursor);
    return diff < 0n ? -1 : (diff > 0n ? 1 : 0);
  });
  return list;
}

export function clearLiveScanProgress() {
  entries = Object.create(null);
  latestCursor = null;
}
