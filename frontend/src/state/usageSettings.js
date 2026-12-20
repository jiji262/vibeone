import { reactive } from "vue";
import { usageApi } from "../services/usageApi.js";
import { deleteScope } from "./usageQuery.js";

const SOURCE_CONTROLS = { relay: { readOnly: true, toggle: null }, claude: { readOnly: false, toggle: "UpdateUsageSettings" }, codex: { readOnly: false, toggle: "UpdateUsageSettings" } };
const SETTING_METHODS = { agent: "SetUsageAgentEnabled", otel: "SetUsageOTelEnabled", price: "CheckUsagePriceCatalogUpdate" };
const SOURCE_KEYS = { claude: "claudeCode", codex: "codex" };
const SCAN_MODES = new Set(["scan", "rebuild_index"]);

function text(value) { return typeof value === "string" ? value.trim() : ""; }
function record(value) { return value && typeof value === "object" && !Array.isArray(value) ? value : null; }
function uniqueText(values) { return [...new Set((Array.isArray(values) ? values : []).map(text).filter(Boolean))]; }
function sourceKey(sourceID) { return SOURCE_KEYS[sourceID] || ""; }
function actionError(error) { return error instanceof Error ? error.message : text(error) || "服务错误"; }
function validIdentity(value) { return /^[a-z][a-z0-9_-]*:[a-zA-Z0-9._:-]+$/.test(text(value)); }

export function normalizeRoots(autoRoots, customRoots) {
  const auto = uniqueText(autoRoots);
  return { auto, custom: uniqueText(customRoots).filter((root) => !auto.includes(root)) };
}

function copySource(source = {}) {
  const roots = normalizeRoots(source.autoRoots || source.discoveredRoots, source.roots);
  return { enabled: Boolean(source.enabled), roots: roots.custom, autoRoots: roots.auto };
}

function validSource(source) { return Boolean(record(source) && (source.roots === undefined || Array.isArray(source.roots)) && (source.autoRoots === undefined || Array.isArray(source.autoRoots))); }
function validSettings(value) {
  const settings = record(value);
  return Boolean(settings && Number.isFinite(settings.scanIntervalMinutes) && Number.isFinite(settings.backfillDays) && record(settings.sources) && validSource(settings.sources.claudeCode) && validSource(settings.sources.codex));
}

function normalizedSettings(settings) {
  const pricing = record(settings.pricing) || {};
  return { ...settings, sources: { claudeCode: copySource(settings.sources.claudeCode), codex: copySource(settings.sources.codex) }, pricing: { ...pricing, modelAliases: record(pricing.modelAliases) || {} } };
}

function createStoreState() {
  return reactive({ settings: { otelEnabled: false }, health: null, priceResult: null, communityResult: null, communityNotice: "", ready: false, loading: false, saving: false, error: "", lastAction: "", revision: 0 });
}

function healthTime(health) { const value = Date.parse(health?.generatedAt); return Number.isFinite(value) ? value : Number.NEGATIVE_INFINITY; }
function acceptHealth(store, health) {
  if (health && (!store.health || healthTime(health) >= healthTime(store.health))) store.health = health;
}

function sourceUpdate(source) { return { enabled: Boolean(source?.enabled), roots: uniqueText(source?.roots) }; }
function settingsUpdatePayload(settings) {
  if (!validSettings(settings)) return null;
  return { sources: { claudeCode: sourceUpdate(settings.sources.claudeCode), codex: sourceUpdate(settings.sources.codex) }, modelAliases: settings.pricing.modelAliases, scanIntervalMinutes: settings.scanIntervalMinutes, backfillDays: settings.backfillDays, communityPriceAutoUpdate: settings.communityPriceAutoUpdate !== false };
}

function mergedSettings(nextSettings, result) {
  const resultSources = record(result?.sources) || {};
  const mergedSources = Object.fromEntries(["claudeCode", "codex"].map((key) => [key, { ...nextSettings.sources[key], ...record(resultSources[key]) }]));
  return normalizedSettings({ ...nextSettings, ...record(result), sources: mergedSources, pricing: { ...nextSettings.pricing, ...record(result?.pricing) } });
}

function createMutationContext(store) { return { confirmed: null, pending: [], tail: Promise.resolve(), serviceActions: 0, store }; }
function rebase(context) { return context.pending.reduce((settings, item) => item.apply(settings), context.confirmed); }
function syncSaving(context) { context.store.saving = context.pending.length > 0 || context.serviceActions > 0; }
function render(context) { context.store.settings = rebase(context); syncSaving(context); }

function enqueueMutation(store, context, api, action, apply) {
  if (!store.ready || !context.confirmed) return Promise.resolve(null);
  const item = { revision: ++store.revision, apply };
  context.pending.push(item);
  render(context);
  const execute = async () => {
    const position = context.pending.indexOf(item);
    if (position < 0) return null;
    const next = context.pending.slice(0, position + 1).reduce((settings, pending) => pending.apply(settings), context.confirmed);
    const payload = settingsUpdatePayload(next);
    if (!payload) { store.error = "设置数据不完整，未保存"; return null; }
    store.lastAction = action;
    try {
      const result = await api.saveSettings(payload);
      context.confirmed = mergedSettings(next, result);
      return result;
    } catch (error) {
      store.error = actionError(error);
      return null;
    } finally {
      const index = context.pending.indexOf(item);
      if (index >= 0) context.pending.splice(index, 1);
      render(context);
    }
  };
  const task = context.tail.then(execute, execute);
  context.tail = task.catch(() => null);
  return task;
}

function createLoader(store, context, api) {
  return async () => {
    store.loading = true;
    store.error = "";
    const [settingsResult, healthResult, noticeResult] = await Promise.allSettled([api.settings?.(), api.health?.(), api.communityPriceNotice?.()]);
    if (settingsResult.status === "fulfilled" && validSettings(settingsResult.value)) {
      context.confirmed = normalizedSettings(settingsResult.value);
      context.pending = [];
      store.ready = true;
      render(context);
    } else {
      store.ready = false;
      store.error = settingsResult.status === "rejected" ? actionError(settingsResult.reason) : "用量设置数据不完整";
    }
    if (healthResult.status === "fulfilled" && healthResult.value) store.health = healthResult.value;
    else if (!store.error && healthResult.status === "rejected") store.error = actionError(healthResult.reason);
    // 社区价许可声明是静态文本,与设置无关;读不到只是不显示,不占用设置的错误行。
    if (noticeResult.status === "fulfilled" && typeof noticeResult.value === "string") store.communityNotice = noticeResult.value;
    store.loading = false;
    return store.ready ? store.settings : null;
  };
}

function sourceChange(sourceID, change) {
  const key = sourceKey(sourceID);
  return key ? (settings) => {
    const next = normalizedSettings(settings);
    next.sources[key] = copySource(change(next.sources[key]));
    return next;
  } : null;
}

function createSourceActions(store, context, api) {
  return {
    setSourceEnabled(sourceID, enabled) { const apply = sourceChange(sourceID, (source) => ({ ...source, enabled: Boolean(enabled) })); return apply ? enqueueMutation(store, context, api, "UpdateUsageSettings", apply) : Promise.resolve(null); },
    addSourceRoot(sourceID, root) { const value = text(root); const apply = sourceChange(sourceID, (source) => ({ ...source, roots: uniqueText([...source.roots, value]) })); return value && apply ? enqueueMutation(store, context, api, "UpdateUsageSettings", apply) : Promise.resolve(null); },
    removeSourceRoot(sourceID, root) { const value = text(root); const apply = sourceChange(sourceID, (source) => ({ ...source, roots: source.roots.filter((item) => item !== value) })); return value && apply ? enqueueMutation(store, context, api, "UpdateUsageSettings", apply) : Promise.resolve(null); },
    setModelAlias(alias, value) {
      const name = text(alias);
      const allowed = new Set((store.settings?.pricing?.officialModels || []).map((item) => text(item?.value)));
      if (!name || !allowed.has(value)) return Promise.resolve(null);
      return enqueueMutation(store, context, api, "UpdateUsageSettings", (settings) => ({ ...settings, pricing: { ...settings.pricing, modelAliases: { ...settings.pricing.modelAliases, [name]: value } } }));
    },
    setCommunityAutoUpdate(enabled) { return enqueueMutation(store, context, api, "UpdateUsageSettings", (settings) => ({ ...settings, communityPriceAutoUpdate: Boolean(enabled) })); },
  };
}

// 价格表 / 社区价格表变化后整份重读设置,让版本、清单与开关一起刷新;失败时保留旧数据并说明。
function createSettingsReloader(store, context, api) {
  return async (failureText) => {
    const settings = await Promise.resolve(api.settings?.()).catch(() => null);
    if (!validSettings(settings)) { store.error = failureText; return false; }
    context.confirmed = normalizedSettings(settings);
    context.pending = [];
    store.settings = context.confirmed;
    return true;
  };
}

function createServiceActions(store, context, api) {
  const run = async (action, callback) => {
    store.error = ""; store.lastAction = action; context.serviceActions += 1; syncSaving(context);
    try { return await callback(); } catch (error) { store.error = actionError(error); return null; } finally { context.serviceActions -= 1; syncSaving(context); }
  };
  const reloadSettings = createSettingsReloader(store, context, api);
  const refreshHealth = async () => {
    const health = await Promise.resolve(api.health?.()).catch(() => null);
    acceptHealth(store, health);
  };
  return {
    setAgentEnabled: (enabled) => run("SetUsageAgentEnabled", async () => { const result = await api.setAgentEnabled(Boolean(enabled)); if (result !== null) await refreshHealth(); return result; }),
    setOTelEnabled: (enabled) => run("SetUsageOTelEnabled", async () => { const result = await api.setOTelEnabled(Boolean(enabled)); if (store.settings) store.settings.otelEnabled = result?.enabled ?? Boolean(enabled); if (result !== null) await refreshHealth(); return result; }),
    async checkPriceCatalogUpdate() {
      const result = await run("CheckUsagePriceCatalogUpdate", () => api.checkPriceCatalogUpdate());
      if (result === null || !(await reloadSettings("价格表已更新，但设置重载失败；仍显示旧数据"))) return null;
      store.priceResult = result;
      return result;
    },
    async updateCommunityPrices() {
      const result = await run("UpdateUsageCommunityPrices", () => api.updateCommunityPrices());
      if (result === null || !(await reloadSettings("社区价格表检查完成，但设置重载失败；仍显示旧数据"))) return null;
      store.communityResult = result;
      return result;
    },
    scan: (mode = "scan", sourceIDs = []) => run("RunUsageScan", () => api.scan(scanRequest(mode, sourceIDs))),
    exportCurrent: (filter, format = "json") => run("ExportUsage", () => api.exportData({ filter, format })),
    // 另存为:先按筛选生成导出,再只把文件标识交给 Go 侧弹保存框;取消返回空串,失败返回 null。
    saveExport: (filter, format = "csv") => run("SaveUsageExport", async () => {
      const result = await api.exportData({ filter, format });
      const id = text(result?.artifact?.id);
      if (!id) throw new Error("导出没有生成文件");
      return text(await api.saveExport(id));
    }),
    // 返回 changed 时后端一个文件都没删,但占用可能变了,同样重读状态。
    removeLegacyDatabase: () => run("RemoveUsageLegacyDatabase", async () => { const result = await api.removeLegacyDatabase(); await refreshHealth(); return result; }),
    deleteIdentities(identities) { const scope = deleteScope((Array.isArray(identities) ? identities : []).filter(validIdentity)); return scope.identities.length ? run("DeleteUsage", () => api.remove(scope)) : Promise.resolve(null); },
  };
}

export function sourceControl(sourceID) { return SOURCE_CONTROLS[sourceID] || { readOnly: true, toggle: null }; }
export function settingMethod(setting) { return SETTING_METHODS[setting] || null; }
export function scanRequest(mode = "scan", sourceIDs = []) { return { sourceIDs: uniqueText(sourceIDs), mode: SCAN_MODES.has(mode) ? mode : "scan" }; }
export function createUsageSettingsStore(api = usageApi) {
  const store = createStoreState();
  const context = createMutationContext(store);
  return Object.assign(store, { load: createLoader(store, context, api) }, createSourceActions(store, context, api), createServiceActions(store, context, api));
}
