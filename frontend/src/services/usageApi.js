import * as generatedUsageBindings from "../../bindings/cursor/internal/bridge/usageservice.js";

const DEFAULT_ARTIFACT_PAGE_BYTES = 256 << 10;

function record(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : {};
}

function listResult(value) {
  const result = record(value);
  return { ...result, items: Array.isArray(result.items) ? result.items : [], nextCursor: typeof result.nextCursor === "string" ? result.nextCursor : "" };
}

function dashboardResult(value) {
  const result = record(value);
  return {
    ...result,
    kpis: Array.isArray(result.kpis) ? result.kpis : [],
    dailyBuckets: Array.isArray(result.dailyBuckets) ? result.dailyBuckets : [],
    heatmap: Array.isArray(result.heatmap) ? result.heatmap : [],
    thirtyMinuteBuckets: Array.isArray(result.thirtyMinuteBuckets) ? result.thirtyMinuteBuckets : [],
    rankings: Array.isArray(result.rankings) ? result.rankings : [],
  };
}

function healthResult(value) {
  const result = record(value);
  return { ...result, sources: Array.isArray(result.sources) ? result.sources : [], gaps: Array.isArray(result.gaps) ? result.gaps : [] };
}

function settingsResult(value) {
  const result = record(value);
  return { ...result, sources: record(result.sources) };
}

function requiredRecord(value, field) {
  const result = record(value);
  if (result !== value) throw new TypeError(`${field} must be an object`);
  return result;
}

function listQuery(value, allowsSessionID = false) {
  const query = requiredRecord(value, "query");
  const filter = requiredRecord(query.filter, "filter");
  if (query.cursor != null && typeof query.cursor !== "string") throw new TypeError("cursor must be a string");
  if (query.limit != null && (!Number.isInteger(query.limit) || query.limit < 1)) throw new TypeError("limit must be a positive integer");
  if (query.aggregationVersion != null && typeof query.aggregationVersion !== "string") throw new TypeError("aggregationVersion must be a string");
  if (allowsSessionID && query.sessionId != null && typeof query.sessionId !== "string") throw new TypeError("sessionId must be a string");
  return {
    filter,
    ...(query.cursor == null ? {} : { cursor: query.cursor }),
    ...(query.limit == null ? {} : { limit: query.limit }),
    ...(query.aggregationVersion == null ? {} : { aggregationVersion: query.aggregationVersion }),
    ...(allowsSessionID && query.sessionId != null ? { sessionId: query.sessionId } : {}),
  };
}

function scanRequest(value) {
  const request = requiredRecord(value, "scan request");
  if (!Array.isArray(request.sourceIDs) || request.sourceIDs.some((id) => typeof id !== "string" || !id)) throw new TypeError("sourceIDs must be string[]");
  if (!["scan", "rebuild_index"].includes(request.mode)) throw new TypeError("mode must be scan or rebuild_index");
  return { sourceIDs: [...request.sourceIDs], mode: request.mode };
}

function scanQueueToken(value) {
  if (typeof value !== "string" || !value.trim()) throw new TypeError("scan queue token must be a non-empty string");
  return value.trim();
}

function exportRequest(value) {
  const request = requiredRecord(value, "export request");
  const filter = requiredRecord(request.filter, "filter");
  if (typeof request.format !== "string" || !request.format.trim()) throw new TypeError("format must be a string");
  return { filter, format: request.format };
}

// 另存为只传导出文件标识;保存路径由 Go 侧系统保存框决定,前端不经手。
function exportArtifactID(value) {
  if (typeof value !== "string" || !value.trim()) throw new TypeError("artifact id must be a non-empty string");
  return value;
}

function artifactQuery(value) {
  const query = requiredRecord(value, "artifact query");
  if (typeof query.id !== "string" || !query.id.trim()) throw new TypeError("artifact id must be a string");
  const offset = query.offset ?? 0;
  const limit = query.limit ?? DEFAULT_ARTIFACT_PAGE_BYTES;
  if (!Number.isSafeInteger(offset) || offset < 0) throw new TypeError("artifact offset must be a non-negative integer");
  if (!Number.isSafeInteger(limit) || limit < 0) throw new TypeError("artifact limit must be a non-negative integer");
  return { id: query.id, offset, limit };
}

function createInvoker(bindings) {
  return (name, ...args) => {
    const method = bindings?.[name];
    if (typeof method !== "function") throw new Error(`UsageService bindings unavailable: ${name}`);
    return method(...args);
  };
}

function recordsResult(result) {
  return {
    items: Array.isArray(result?.items) ? result.items : [],
    nextCursor: typeof result?.nextCursor === "string" ? result.nextCursor : "",
    total: Number.isFinite(Number(result?.total)) ? Number(result.total) : 0,
  };
}

function annualQuery(value) {
  const query = requiredRecord(value, "annual query");
  if (!Number.isInteger(query.year)) throw new TypeError("year must be an integer");
  if (typeof query.timezone !== "string" || !query.timezone) throw new TypeError("timezone must be a string");
  return { year: query.year, timezone: query.timezone };
}

function annualResult(value) {
  const result = record(value);
  const lists = ["days", "weekdayHours", "models", "tools"].map((field) => [field, Array.isArray(result[field]) ? result[field] : []]);
  return { ...result, ...Object.fromEntries(lists) };
}

const ANNUAL_FILE_KINDS = ["rings", "feather", "report-image", "report-pdf"];

// 只传图和种类;文件名、保存路径、PDF 里链接的地址都由 Go 侧决定。
function annualFile(value) {
  const { kind, year, images, links } = requiredRecord(value, "annual file");
  if (!ANNUAL_FILE_KINDS.includes(kind)) throw new TypeError("kind is unknown");
  if (!Array.isArray(images) || images.length === 0 || images.some((image) => typeof image !== "string" || !image)) {
    throw new TypeError("images must be non-empty strings");
  }
  if (!Array.isArray(links)) throw new TypeError("links must be an array");
  return { kind, year, images, links: links.map(({ page, left, top, width, height }) => ({ page, left, top, width, height })) };
}

// 只传图和网页标题;链接的地址、网页内容都由 Go 侧决定。
function annualShareRequest(value) {
  const { image, title } = requiredRecord(value, "annual share");
  if (typeof image !== "string" || !image) throw new TypeError("image must be a non-empty string");
  if (typeof title !== "string" || !title) throw new TypeError("title must be a non-empty string");
  return { image, title };
}

function annualShareResult(value) {
  const { state = "", url = "", reach = "", expiresAt = "", problem = "" } = record(value);
  return { state, url, reach, expiresAt, problem };
}

export function createUsageApi(bindings = generatedUsageBindings) {
  const invoke = createInvoker(bindings);
  return {
    dashboard: async (filter) => dashboardResult(await invoke("GetUsageDashboard", filter)),
    sessions: (query) => invoke("ListUsageSessions", listQuery(query)).then(listResult),
    dailyRecords: (query) => invoke("ListUsageDailyRecords", listQuery(query)).then(recordsResult),
    annualSummary: async (query) => annualResult(await invoke("GetUsageAnnualSummary", annualQuery(query))),
    saveAnnualFile: (file) => invoke("SaveUsageAnnualFile", annualFile(file)),
    shareAnnualReport: async (request) => annualShareResult(await invoke("ShareUsageAnnualReport", annualShareRequest(request))),
    annualShare: async () => annualShareResult(await invoke("GetUsageAnnualShare")),
    stopAnnualShare: async () => annualShareResult(await invoke("StopUsageAnnualShare")),
    session: (id) => invoke("GetUsageSession", id),
    requests: (query) => invoke("ListUsageRequests", listQuery(query, true)).then(listResult),
    request: (id) => invoke("GetUsageRequest", id),
    artifact: (query) => invoke("GetUsageArtifact", artifactQuery(query)),
    search: async (query) => listResult(await invoke("SearchUsage", query)),
    settings: async () => settingsResult(await invoke("GetUsageSettings")),
    saveSettings: (payload) => invoke("UpdateUsageSettings", payload),
    scan: (request) => invoke("RunUsageScan", scanRequest(request)),
    scanStatus: (queueToken) => invoke("GetUsageScanStatus", scanQueueToken(queueToken)),
    stopScan: () => invoke("StopUsageScan"),
    exportData: (request) => invoke("ExportUsage", exportRequest(request)),
    saveExport: (artifactID) => invoke("SaveUsageExport", exportArtifactID(artifactID)),
    remove: (scope) => invoke("DeleteUsage", scope),
    removeLegacyDatabase: () => invoke("RemoveUsageLegacyDatabase"),
    health: async () => healthResult(await invoke("GetUsageHealth")),
    setAgentEnabled: (enabled) => invoke("SetUsageAgentEnabled", enabled),
    setOTelEnabled: (enabled) => invoke("SetUsageOTelEnabled", enabled),
    checkPriceCatalogUpdate: () => invoke("CheckUsagePriceCatalogUpdate"),
    updateCommunityPrices: () => invoke("UpdateUsageCommunityPrices"),
    communityPriceNotice: () => invoke("GetUsageCommunityPriceNotice"),
  };
}

export const usageApi = createUsageApi();
