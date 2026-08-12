import { formatDuration, formatMoney, formatTokens } from "../../state/usageFormat.js";

const MICRO_USD = 1_000_000;

function record(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : {};
}

function text(value) {
  return typeof value === "string" ? value : "";
}

function finiteNumber(value) {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function firstText(...values) {
  return values.map(text).find(Boolean) || "";
}

function addWhenKnown(target, key, value) {
  if (value !== "" && value !== null && value !== undefined) target[key] = value;
}

function microUsdValue(source) {
  const direct = finiteNumber(source.estimatedCost);
  if (direct !== null) return direct;
  const micro = finiteNumber(source.estimatedCostMicroUsd);
  return micro === null ? null : micro / MICRO_USD;
}

function totalTokens(value) {
  const usage = record(value);
  const values = Object.values(usage).map(finiteNumber).filter((item) => item !== null);
  return values.length ? values.reduce((total, item) => total + item, 0) : null;
}

function durationSeconds(startedAt, endedAt) {
  const milliseconds = durationMilliseconds(startedAt, endedAt);
  return milliseconds === null ? null : Math.floor(milliseconds / 1000);
}

function durationMilliseconds(startedAt, endedAt) {
  const start = new Date(startedAt).getTime();
  const end = new Date(endedAt).getTime();
  return Number.isFinite(start) && Number.isFinite(end) && end >= start ? end - start : null;
}

function rowCost(source) {
  const hasCost = finiteNumber(source.estimatedCost) !== null || finiteNumber(source.estimatedCostMicroUsd) !== null
    || source.estimatedCost === null || source.estimatedCostMicroUsd === null;
  if (!hasCost) return {};
  const estimatedCost = microUsdValue(source);
  return { estimatedCost, costText: formatMoney(estimatedCost) };
}

export function sessionRow(value) {
  const source = record(value);
  const session = record(source.session);
  const row = {
    id: firstText(session.id, source.id),
    source: firstText(session.sourceId, source.sourceTool, source.source),
    nativeID: firstText(session.nativeId, source.nativeSessionID, source.nativeID),
    parentID: firstText(session.parentId, source.parentID, source.parentId),
    captureLevel: firstText(session.captureLevel, source.captureLevel),
  };
  addWhenKnown(row, "project", firstText(session.project, source.project));
  const models = Array.isArray(source.models) ? source.models : Array.isArray(session.models) ? session.models : [];
  if (models.length) row.models = models;
  addWhenKnown(row, "status", firstText(session.status, source.status));
  addWhenKnown(row, "startedAt", firstText(session.startedAt, source.startedAt));
  addWhenKnown(row, "endedAt", firstText(session.endedAt, source.endedAt));
  const totalSeconds = finiteNumber(source.totalSeconds) ?? durationSeconds(row.startedAt, row.endedAt);
  const activeSeconds = finiteNumber(source.activeSeconds) ?? finiteNumber(session.activeSeconds);
  addWhenKnown(row, "totalSeconds", totalSeconds);
  addWhenKnown(row, "activeSeconds", activeSeconds);
  if (totalSeconds !== null) row.totalDurationText = formatDuration(totalSeconds);
  if (activeSeconds !== null) row.activeDurationText = formatDuration(activeSeconds);
  const tokenTotal = finiteNumber(source.tokens) ?? totalTokens(session.tokenUsage ?? source.tokenUsage);
  addWhenKnown(row, "tokens", tokenTotal);
  if (tokenTotal !== null) row.tokensText = formatTokens(tokenTotal);
  Object.assign(row, rowCost(source));
  return row;
}

export function requestRow(value) {
  const source = record(value);
  const request = record(source.request);
  const startedAt = firstText(request.startedAt, source.startedAt);
  const endedAt = firstText(request.endedAt, source.endedAt);
  const latencyMillis = finiteNumber(source.latencyMillis)
    ?? finiteNumber(source.latencyMs)
    ?? durationMilliseconds(startedAt, endedAt);
  const tokenTotal = finiteNumber(source.tokens) ?? totalTokens(request.tokenUsage ?? source.tokenUsage);
  const row = {
    id: firstText(request.id, source.id),
    requestCount: 1,
    attemptCount: finiteNumber(source.attemptCount) ?? finiteNumber(source.attempts) ?? 0,
    status: firstText(request.status, source.status),
    model: firstText(request.model, source.model),
    source: firstText(request.sourceId, source.sourceTool, source.source),
    captureLevel: firstText(request.captureLevel, source.captureLevel),
  };
  addWhenKnown(row, "sessionID", firstText(request.sessionId, source.sessionID, source.sessionId));
  addWhenKnown(row, "startedAt", startedAt);
  addWhenKnown(row, "endedAt", endedAt);
  addWhenKnown(row, "latencyMillis", latencyMillis);
  if (latencyMillis !== null) row.latencyText = `${latencyMillis}ms`;
  addWhenKnown(row, "tokens", tokenTotal);
  if (tokenTotal !== null) row.tokensText = formatTokens(tokenTotal);
  Object.assign(row, rowCost(source));
  return row;
}

function addAggregationVersion(query, aggregationVersion) {
  if (typeof aggregationVersion === "string" && aggregationVersion.trim()) query.aggregationVersion = aggregationVersion;
  return query;
}

export function sessionListQuery(filter, cursor = "", limit = 50, aggregationVersion = "") {
  return addAggregationVersion({ filter, cursor, limit }, aggregationVersion);
}

export function requestListQuery(filter, text = "", cursor = "", limit = 50, aggregationVersion = "") {
  const needle = text.trim();
  return addAggregationVersion(needle ? { filter, text: needle, cursor, limit } : { filter, cursor, limit }, aggregationVersion);
}

export function createSessionDetailController(api, apply) {
  let version = 0;
  const update = typeof apply === "function" ? apply : () => {};
  const message = (error) => error instanceof Error ? error.message : String(error || "加载失败");
  function invalidate() {
    version += 1;
  }
  return {
    invalidate,
    reset() {
      invalidate();
      update({ detail: null, loading: false, error: "" });
    },
    async open(id) {
      const current = ++version;
      update({ loading: true, error: "" });
      try {
        const detail = await api.session(id);
        if (current === version) update({ detail });
      } catch (error) {
        if (current === version) update({ error: message(error) });
      } finally {
        if (current === version) update({ loading: false });
      }
    },
  };
}

export function createRequestExplorer(api) {
  return {
    load(filter, text = "", cursor = "", limit = 50, aggregationVersion = "") {
      const query = requestListQuery(filter, text, cursor, limit, aggregationVersion);
      return text.trim() ? api.search(query) : api.requests(query);
    },
  };
}

export function createDebouncedRequestLoader(load, delay = 250) {
  let timeoutID = null;
  return (...args) => {
    if (timeoutID !== null) clearTimeout(timeoutID);
    timeoutID = setTimeout(() => {
      timeoutID = null;
      load(...args);
    }, delay);
  };
}

export function createSearchTextSync() {
  let pendingLocalText = null;
  return {
    local(value) {
      pendingLocalText = value;
    },
    shouldReload(value, currentValue) {
      if (value === pendingLocalText) {
        pendingLocalText = null;
        return false;
      }
      pendingLocalText = null;
      return value !== currentValue;
    },
  };
}

export function requestNavigation(row) {
  const source = record(row);
  const entityType = firstText(source.entityType, "request");
  if (entityType === "session" && source.id) return { name: "usage-session", id: source.id };
  if (entityType === "request" && source.id) return { name: "usage-request-detail", id: source.id };
  if (entityType === "attempt" && source.requestID) return { name: "usage-request-detail", id: source.requestID };
  return null;
}

export function paneResultPage(value) {
  const source = record(value);
  if (!Object.keys(source).length) return null;
  return {
    items: Array.isArray(source.items) ? source.items : [],
    nextCursor: typeof source.nextCursor === "string" ? source.nextCursor : "",
  };
}
