// 扫描状态卡的纯视图模型:把 scanProgress 事件折成 带速率/ETA 的展示行。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载。

const SOURCE_LABELS = {
  "claude-code": "Claude Code",
  codex: "Codex",
  "cursorhub-legacy": "历史归档",
};

// 速率用指数滑动平均:进度事件按 1s 节流到达,单点差分抖动大。
const RATE_SMOOTHING = 0.3;

export function createScanTracker(now = () => Date.now()) {
  const samples = new Map();
  return {
    // 每次进度事件调用;返回带速率的展示行数组(扫描中的 source)。
    update(scanProgress) {
      const rows = [];
      const active = new Set();
      for (const [sourceID, progress] of Object.entries(scanProgress || {})) {
        if (!progress || !(progress.total > 0)) continue;
        const done = progress.completed >= progress.total;
        if (done) {
          samples.delete(sourceID);
          continue;
        }
        active.add(sourceID);
        const at = now();
        const previous = samples.get(sourceID);
        let rate = previous?.rate || 0;
        if (previous && at > previous.at && progress.completed > previous.completed) {
          const instant = ((progress.completed - previous.completed) / (at - previous.at)) * 1000;
          rate = previous.rate > 0 ? previous.rate + RATE_SMOOTHING * (instant - previous.rate) : instant;
        }
        samples.set(sourceID, { at, completed: progress.completed, rate });
        rows.push(scanRow(sourceID, progress, rate));
      }
      for (const key of [...samples.keys()]) {
        if (!active.has(key)) samples.delete(key);
      }
      return rows;
    },
  };
}

function scanRow(sourceID, progress, rate) {
  const remaining = Math.max(0, progress.total - progress.completed);
  return {
    sourceID,
    label: SOURCE_LABELS[sourceID] || sourceID,
    completed: progress.completed,
    total: progress.total,
    imported: progress.imported || 0,
    percent: Math.min(100, Math.floor((progress.completed / progress.total) * 100)),
    etaText: rate > 0.01 ? formatEta(remaining / rate) : "",
    lastError: progress.lastError || "",
  };
}

// 纯跳过型扫描不打横幅:数据已在,进度全是「确认无变化」,横幅只会造成
// 「每次打开都在扫」的误解(同类工具一致:UI 读快照,扫描只在有真实
// 摄入时可见)。首扫(骨架期,还没有任何数字)仍显示进度;有错误的行也保留。
export function visibleScanRows(rows, skeletonActive) {
  if (skeletonActive) return rows;
  return (rows || []).filter((row) => row.imported > 0 || row.lastError);
}

export function formatEta(seconds) {
  if (!Number.isFinite(seconds) || seconds <= 0) return "";
  if (seconds < 90) return "剩余不到 2 分钟";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `剩余约 ${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  return `剩余约 ${hours} 小时 ${minutes % 60} 分钟`;
}

// 把 Health.scanProgress 快照并进事件态:页面刚打开时事件流还没来,快照先把
// 横幅立起来;两边都有时取更大的 completed(事件流可能领先快照,反之亦然)。
export function mergeScanSources(eventProgress, healthSnapshots) {
  const merged = {};
  for (const [sourceID, progress] of Object.entries(eventProgress || {})) {
    if (progress && progress.total > 0)
      merged[sourceID] = { completed: progress.completed, total: progress.total, imported: progress.imported || 0 };
  }
  for (const snapshot of healthSnapshots || []) {
    const existing = merged[snapshot.sourceId];
    // Health 快照没有 imported 维度,合并时保留事件流侧的值。
    const candidate = {
      completed: snapshot.completedCandidates,
      total: snapshot.discovered,
      imported: existing?.imported || 0,
    };
    if (!existing || candidate.completed > existing.completed) merged[snapshot.sourceId] = candidate;
  }
  return merged;
}

// 首扫尚未产出任何数据时,KPI 区显示骨架而非一排 "—"。
export function scanSkeletonActive(scanRows, kpiRows) {
  if (!scanRows.length) return false;
  return (kpiRows || []).every((row) => row.every((kpi) => kpi.value === "—"));
}
