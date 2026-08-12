import { queryFromRoute, queryToRoute, toUsageParams } from "./usageQuery.js";

const LIST_LIMIT = 100;
const FILTER_FIELDS = ["fromUTC", "toUTC", "timezone", "pricingMode", "tools", "provenanceSources", "models", "projects", "devices", "terminals", "captureLevels"];
const UNSCOPED_GAP_FILTERS = ["models", "projects", "terminals", "captureLevels", "devices"];
const DASHBOARD_PANES = new Set(["overview", "sessions", "requests"]);

const TOKEN_COMPONENTS = [
  "inputNonCached", "inputCacheRead", "inputCacheWrite", "inputCacheWrite5m",
  "inputCacheWrite1h", "inputCacheWriteUnknown", "outputNonReasoning", "outputReasoning",
];

function record(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : {};
}

function text(value) {
  return value instanceof Error ? value.message : String(value || "加载失败");
}

function bucketBounds(bucket) {
  const source = record(bucket);
  return {
    fromUTC: source.bucketStartUTC || source.startAt || "",
    toUTC: source.bucketEndUTC || source.endAt || "",
    timezone: source.timezone || "",
    aggregationVersion: source.aggregationVersion || "",
  };
}

function timestamp(value) {
  const result = new Date(value).getTime();
  return Number.isFinite(result) ? result : Number.NaN;
}

function overlaps(bucket, gap) {
  const from = timestamp(bucket.fromUTC);
  const to = timestamp(bucket.toUTC);
  const gapFrom = timestamp(gap?.from);
  const gapTo = timestamp(gap?.to);
  return [from, to, gapFrom, gapTo].every(Number.isFinite) && gapFrom <= to && gapTo >= from;
}

function matchesGapSource(gap, query) {
  if (UNSCOPED_GAP_FILTERS.some((key) => Array.isArray(query?.[key]) && query[key].length)) return false;
  const tools = Array.isArray(query?.tools) ? query.tools : [];
  const provenance = Array.isArray(query?.provenanceSources) ? query.provenanceSources : [];
  const source = gap?.sourceId || gap?.sourceID || gap?.source || "";
  return (!tools.length || tools.includes(source)) && (!provenance.length || provenance.includes(source));
}

function listPane(value) {
  const result = record(value);
  return {
    items: Array.isArray(result.items) ? result.items : [],
    nextCursor: typeof result.nextCursor === "string" ? result.nextCursor : "",
    gaps: Array.isArray(result.gaps) ? result.gaps : [],
    error: "",
  };
}

async function loadPane(method, query) {
  try {
    return listPane(await method(query));
  } catch (error) {
    return { items: [], nextCursor: "", gaps: [], error: text(error) };
  }
}

function uniqueGaps(...groups) {
  const seen = new Set();
  return groups.flat().filter((gap) => {
    const value = JSON.stringify(gap);
    if (seen.has(value)) return false;
    seen.add(value);
    return true;
  });
}

function bucketInside(bounds, bucket) {
  const from = timestamp(bounds.fromUTC);
  const to = timestamp(bounds.toUTC);
  const bucketFrom = timestamp(bucketBounds(bucket).fromUTC);
  const bucketTo = timestamp(bucketBounds(bucket).toUTC);
  return [from, to, bucketFrom, bucketTo].every(Number.isFinite) && bucketFrom >= from && bucketTo <= to;
}

function pane(value) {
  return DASHBOARD_PANES.has(value) ? value : "overview";
}

function searchText(value) {
  return typeof value === "string" ? value.trim() : "";
}

export function chartBucket(bucket) {
  const source = record(bucket);
  const bounds = bucketBounds(source);
  const result = {
    bucketStartUTC: bounds.fromUTC,
    bucketEndUTC: bounds.toUTC,
    timezone: bounds.timezone,
    aggregationVersion: bounds.aggregationVersion,
    gaps: Array.isArray(source.gaps) ? source.gaps : [],
  };
  if ("priceCoverage" in source) result.priceCoverage = record(source.priceCoverage);
  if ("known" in source) result.known = Boolean(source.known);
  return result;
}

export function heatmapBucket(cell, buckets) {
  const source = record(cell);
  const bounds = bucketBounds(source);
  const gaps = uniqueGaps(
    Array.isArray(source.gaps) ? source.gaps : [],
    (Array.isArray(buckets) ? buckets : []).filter((bucket) => bucketInside(bounds, bucket)).flatMap((bucket) => bucket.gaps || []),
  );
  return chartBucket({ ...source, gaps });
}

export function emptyBucketResult() {
  const pane = () => ({ items: [], nextCursor: "", gaps: [], error: "" });
  return { sessions: pane(), requests: pane(), gaps: [] };
}

export function bucketKnownText(bucket) {
  if (bucket?.known === true) return "聚合字段已知";
  if (bucket?.known === false) return "含未知聚合字段";
  return "聚合状态未知";
}

export function heatmapDateKey(timestamp, timezone = "UTC") {
  const date = new Date(timestamp);
  if (Number.isNaN(date.getTime())) return "未知日期";
  try {
    const parts = new Intl.DateTimeFormat("en-US", { timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit" })
      .formatToParts(date)
      .reduce((result, part) => ({ ...result, [part.type]: part.value }), {});
    return `${parts.year}-${parts.month}-${parts.day}`;
  } catch {
    return date.toISOString().slice(0, 10);
  }
}

function heatmapHour(cell) {
  const hour = Number(cell?.hour);
  return Number.isInteger(hour) && hour >= 0 && hour < 24 ? hour : 0;
}

export function heatmapGridCells(cells) {
  const groups = (Array.isArray(cells) ? cells : []).reduce((result, cell) => {
    const day = heatmapDateKey(cell?.startAt, cell?.timezone);
    (result[day] ||= []).push(cell);
    return result;
  }, {});
  return Object.keys(groups).sort().map((day) => {
    const counts = new Map();
    for (const cell of groups[day]) counts.set(heatmapHour(cell), (counts.get(heatmapHour(cell)) || 0) + 1);
    const seen = new Map();
    const cellsForDay = [...groups[day]].sort((left, right) => timestamp(left?.startAt) - timestamp(right?.startAt)).map((cell) => {
      const hour = heatmapHour(cell);
      const instance = (seen.get(hour) || 0) + 1;
      seen.set(hour, instance);
      return { ...cell, gridColumn: hour + 2, hourCount: counts.get(hour), hourInstance: instance };
    });
    return [day, cellsForDay];
  });
}

export function rankingTokenTotal(usage) {
  let total = 0;
  let known = false;
  for (const key of TOKEN_COMPONENTS) {
    const value = Number(usage?.[key]);
    if (!Number.isFinite(value) || value < 0) continue;
    total += value;
    known = true;
  }
  return known ? total : null;
}

export function transportFilter(query) {
  const source = record(query);
  return FILTER_FIELDS.reduce((filter, key) => {
    if (key in source) filter[key] = source[key];
    return filter;
  }, {});
}

export function scanRequest() {
  return { sourceIDs: [], mode: "scan" };
}

export function exportRequest(query) {
  return { filter: transportFilter(toUsageParams(query)), format: "csv" };
}

export function dashboardRouteQuery(query, activePane = "overview", search = "") {
  const route = { ...queryToRoute(query), pane: pane(activePane) };
  const value = searchText(search);
  return value ? { ...route, search: value } : route;
}

export function dashboardRouteState(routeQuery) {
  const source = record(routeQuery);
  return { query: queryFromRoute(source), pane: pane(source.pane), search: searchText(source.search) };
}

function canonicalDashboardState(query, activePane, search) {
  return dashboardRouteState(dashboardRouteQuery(query, activePane, search));
}

function dashboardStateKey(state) {
  return JSON.stringify(dashboardRouteQuery(state.query, state.pane, state.search));
}

export function createDashboardRouteSync(initialRoute = {}) {
  let current = dashboardRouteState(initialRoute);
  function applyRoute(routeQuery) {
    const state = dashboardRouteState(routeQuery);
    const changed = dashboardStateKey(state) !== dashboardStateKey(current);
    current = state;
    return { state, changed };
  }
  return {
    current: () => current,
    applyRoute,
    update(query, activePane, search) {
      const state = canonicalDashboardState(query, activePane, search);
      if (dashboardStateKey(state) === dashboardStateKey(current)) return null;
      current = state;
      return dashboardRouteQuery(state.query, state.pane, state.search);
    },
  };
}

export function bucketGaps(bucket, health, query) {
  const bounds = bucketBounds(bucket);
  const gaps = Array.isArray(health?.gaps) ? health.gaps : [];
  return gaps.filter((gap) => matchesGapSource(gap, query) && overlaps(bounds, gap));
}

export function drawerHealth(currentHealth, dashboardHealth) {
  return currentHealth || dashboardHealth || {};
}
export function createRefreshRevision() {
  let resource = Symbol("initial resource");
  let revision = 0;
  return (nextResource) => {
    if (nextResource !== resource) { resource = nextResource; revision += 1; }
    return revision;
  };
}
export function matchingPaneResult(result, resultKey, currentKey) {
  return resultKey === currentKey ? result : null;
}
export function headerActionMethod(action) {
  return { scan: "RunUsageScan", export: "ExportUsage", settings: null }[action] ?? null;
}

export function rankingKinds() {
  return ["tools", "models", "projects"];
}

export function bucketQueries(query, bucket) {
  const source = record(query);
  const bounds = bucketBounds(bucket);
  const filter = transportFilter({
    ...source,
    fromUTC: bounds.fromUTC || source.fromUTC,
    toUTC: bounds.toUTC || source.toUTC,
    timezone: bounds.timezone || source.timezone,
  });
  const aggregationVersion = bounds.aggregationVersion;
  const sessionQuery = { filter, cursor: "", limit: LIST_LIMIT, aggregationVersion };
  return { sessions: sessionQuery, requests: { filter: { ...filter }, cursor: "", limit: LIST_LIMIT, aggregationVersion } };
}

export function createBucketLoader(api) {
  return {
    async load(query, bucket) {
      const queries = bucketQueries(query, bucket);
      const sessions = loadPane(api.sessions, queries.sessions);
      const requests = loadPane(api.requests, queries.requests);
      const [sessionResult, requestResult] = await Promise.all([sessions, requests]);
      return {
        sessions: sessionResult,
        requests: requestResult,
        gaps: uniqueGaps(record(bucket).gaps || [], sessionResult.gaps, requestResult.gaps),
      };
    },
  };
}
