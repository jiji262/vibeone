// 扫描状态卡的纯视图模型:把 scanProgress 事件折成 带速率/ETA 的展示行。
// 相对路径而非 @ 别名:本模块被 node --test 直接加载。

const SOURCE_LABELS = {
  "claude-code": "Claude Code",
  codex: "Codex",
  // 与 internal/usage/collector/legacy 的 SourceID 保持一致。
  "vibeone-legacy": "历史归档",
};

const SCAN_STATES = new Set(["queued", "running", "completed"]);

export function scanSubmissionState(submission) {
  const state = typeof submission?.state === "string" ? submission.state : "";
  const queueToken = typeof submission?.queueToken === "string" ? submission.queueToken.trim() : "";
  if (!SCAN_STATES.has(state) || !queueToken) return null;
  return { state, queueToken, failed: submission?.failed === true };
}

export function scanStateActive(state) {
  return state === "submitting" || state === "queued" || state === "running";
}

export function scanButtonText(state) {
  if (state === "submitting") return "正在提交";
  if (state === "queued") return "等待扫描";
  if (state === "running") return "扫描中";
  return "立即扫描";
}

const DEFAULT_SCAN_POLL_DELAY = 800;
const SCAN_POLL_INTERVAL = 1000;
const SCAN_RETRY_INTERVAL = 1500;
const MAX_SCAN_STATUS_FAILURES = 3;

function messageOf(error) {
  return error instanceof Error ? error.message : String(error);
}

// 手动扫描控制器只负责 submitting → queued/running → completed 的任务状态机。
// API、计时器和副作用都由调用方注入，页面只消费快照；node --test 可精确推进轮询。
export function createManualScanController({ api, request, timers = globalThis, onChange, onSettled } = {}) {
  if (!api || typeof api.scan !== "function" || typeof api.scanStatus !== "function" || typeof api.stopScan !== "function") {
    throw new TypeError("manual scan controller requires scan APIs");
  }
  if (typeof request !== "function") throw new TypeError("manual scan controller requires a request factory");
  const setTimer = timers.setTimeout.bind(timers);
  const clearTimer = timers.clearTimeout.bind(timers);
  const notify = typeof onChange === "function" ? onChange : () => {};
  const settled = typeof onSettled === "function" ? onSettled : () => {};
  let state = { busy: false, paused: false, status: "", error: "" };
  let timer = null;
  let queueToken = "";
  let statusFailures = 0;
  let disposed = false;

  function publish(patch) {
    state = { ...state, ...patch };
    notify({ ...state });
  }

  function stopPolling() {
    if (timer !== null) clearTimer(timer);
    timer = null;
  }

  function schedulePoll(token, delay = DEFAULT_SCAN_POLL_DELAY) {
    stopPolling();
    timer = setTimer(() => poll(token), delay);
  }

  function settle(token, failed) {
    if (token !== queueToken) return false;
    stopPolling();
    queueToken = "";
    statusFailures = 0;
    publish({
      status: "",
      error: failed ? "扫描未能完成，请查看采集状态后重试。" : "",
    });
    settled({ failed });
    return true;
  }

  async function poll(token) {
    if (disposed || !token || token !== queueToken) return;
    try {
      const response = await api.scanStatus(token);
      if (disposed || token !== queueToken) return;
      const submission = scanSubmissionState(response);
      if (!submission || submission.queueToken !== token) throw new Error("扫描服务返回了无效的任务状态");
      statusFailures = 0;
      if (submission.state === "completed") {
        settle(token, submission.failed);
        return;
      }
      publish({ status: submission.state });
      schedulePoll(token, SCAN_POLL_INTERVAL);
    } catch (error) {
      if (disposed || token !== queueToken) return;
      statusFailures += 1;
      if (statusFailures < MAX_SCAN_STATUS_FAILURES) {
        schedulePoll(token, SCAN_RETRY_INTERVAL);
        return;
      }
      stopPolling();
      queueToken = "";
      publish({ status: "", error: messageOf(error) });
    }
  }

  async function start() {
    if (disposed || state.busy || scanStateActive(state.status)) return null;
    const wasPaused = state.paused;
    publish({ busy: true, paused: false, status: "submitting", error: "" });
    stopPolling();
    statusFailures = 0;
    try {
      const response = await api.scan(request());
      if (disposed) return null;
      const submission = scanSubmissionState(response);
      if (!submission) throw new Error("扫描服务返回了无效的任务状态");
      queueToken = submission.queueToken;
      publish({ status: submission.state });
      if (submission.state === "completed") settle(submission.queueToken, submission.failed);
      else schedulePoll(submission.queueToken);
      return submission;
    } catch (error) {
      if (disposed) return null;
      stopPolling();
      queueToken = "";
      publish({ paused: wasPaused, status: "", error: messageOf(error) });
      return null;
    } finally {
      if (!disposed) publish({ busy: false });
    }
  }

  async function pause() {
    if (disposed || state.busy) return null;
    publish({ busy: true, error: "" });
    try {
      const result = await api.stopScan();
      if (disposed) return null;
      stopPolling();
      queueToken = "";
      statusFailures = 0;
      publish({ paused: true, status: "" });
      return result;
    } catch (error) {
      if (!disposed) publish({ error: messageOf(error) });
      return null;
    } finally {
      if (!disposed) publish({ busy: false });
    }
  }

  function dispose() {
    disposed = true;
    stopPolling();
    queueToken = "";
  }

  return { start, pause, dispose, snapshot: () => ({ ...state }) };
}

// 速率用指数滑动平均:进度事件按 1s 节流到达,单点差分抖动大。
const RATE_SMOOTHING = 0.3;

const FAILED_PHASE = "failed";
const TERMINAL_PHASES = new Set(["complete", FAILED_PHASE, "skipped"]);

// 有没有来源失败了、没把文件过完(连文件都没列出来时 total 是 0,也算)。全部过完只是个别文件出错
// (终态同样是 failed)不算:那种文件会每轮都失败,算进来就再也不会提示完成。
export function scanAborted(scanProgress) {
  return Object.values(scanProgress || {})
    .some((progress) => progress?.phase === FAILED_PHASE && !(progress.total > 0 && progress.completed >= progress.total));
}

export function createScanTracker(now = () => Date.now()) {
  const samples = new Map();
  return {
    // 每次进度事件调用;返回带速率的展示行数组(扫描中的 source)。
    update(scanProgress) {
      const rows = [];
      const active = new Set();
      for (const [sourceID, progress] of Object.entries(scanProgress || {})) {
        if (!progress || !(progress.total > 0)) continue;
        const done = progress.completed >= progress.total || TERMINAL_PHASES.has(progress.phase);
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
  const phase = typeof progress.phase === "string" ? progress.phase : "";
  const preparing = phase === "preparing" && progress.completed === 0;
  const prepared = Math.min(progress.total, Math.max(0, Number(progress.prepared) || 0));
  const displayCompleted = preparing ? prepared : progress.completed;
  return {
    sourceID,
    label: SOURCE_LABELS[sourceID] || sourceID,
    completed: progress.completed,
    prepared,
    total: progress.total,
    imported: progress.imported || 0,
    pendingWork: Boolean(progress.pendingWork),
    phase,
    preparing,
    percent: Math.min(100, Math.floor((displayCompleted / progress.total) * 100)),
    etaText: !preparing && rate > 0.01 ? formatEta(remaining / rate) : "",
    lastError: progress.lastError || "",
  };
}

// 纯跳过型扫描不打横幅:数据已在,进度全是「确认无变化」,横幅只会造成
// 「每次打开都在扫」的误解(同类工具一致:UI 读快照,扫描只在有真实
// 摄入或已确认存在新增/变化文件时可见)。首扫(骨架期)与手动扫描仍显示;有错误的行保留。
export function visibleScanRows(rows, skeletonActive, manualActive = false) {
  if (skeletonActive || manualActive) return rows;
  return (rows || []).filter((row) => row.imported > 0 || row.pendingWork || row.phase === "preparing" || row.lastError);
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
// 横幅立起来;两边都有时取更大的 completed(事件流可能领先快照,反之亦然),
// 并保留两边更高的 imported / pendingWork 与预检阶段进度。
export function mergeScanSources(eventProgress, ...healthSnapshotGroups) {
  const merged = {};
  for (const [sourceID, progress] of Object.entries(eventProgress || {})) {
    if (progress && progress.total > 0) {
      merged[sourceID] = {
        completed: progress.completed,
        prepared: Number.isFinite(progress.prepared) ? progress.prepared : 0,
        total: progress.total,
        imported: progress.imported || 0,
        pendingWork: Boolean(progress.pendingWork),
        phase: typeof progress.phase === "string" ? progress.phase : "",
        lastError: typeof progress.lastError === "string" ? progress.lastError : "",
      };
    }
  }
  for (const snapshot of healthSnapshotGroups.flatMap((group) => (Array.isArray(group) ? group : []))) {
    if (!snapshot?.sourceId || !(snapshot.discovered > 0)) continue;
    const existing = merged[snapshot.sourceId];
    const candidate = {
      completed: snapshot.completedCandidates,
      prepared: Number.isFinite(snapshot.preparedCandidates) ? snapshot.preparedCandidates : 0,
      total: snapshot.discovered,
      imported: Math.max(existing?.imported || 0, Number.isFinite(snapshot.imported) ? snapshot.imported : 0),
      pendingWork: Boolean(existing?.pendingWork || snapshot.pendingWork === true),
      phase: (typeof snapshot.phase === "string" && snapshot.phase) || existing?.phase || "",
      lastError: existing?.lastError || "",
    };
    if (!existing || candidate.completed > existing.completed) {
      merged[snapshot.sourceId] = candidate;
      continue;
    }
    const { imported, pendingWork } = candidate;
    merged[snapshot.sourceId] = { ...existing, imported, pendingWork };
    if (candidate.completed === existing.completed) {
      merged[snapshot.sourceId].prepared = Math.max(existing.prepared || 0, candidate.prepared);
      merged[snapshot.sourceId].phase = existing.phase || candidate.phase;
    }
  }
  return merged;
}

// 首扫尚未产出任何数据时,KPI 区显示骨架而非一排 "—"。
export function scanSkeletonActive(scanRows, kpiRows) {
  if (!scanRows.length) return false;
  return (kpiRows || []).every((row) => row.every((kpi) => kpi.value === "—"));
}
