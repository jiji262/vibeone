import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import { deleteScope } from "../src/state/usageQuery.js";
import {
  createUsageSettingsStore,
  normalizeRoots,
  scanRequest,
  settingMethod,
  sourceControl,
} from "../src/state/usageSettings.js";

const sourcesTemplate = readFileSync(new URL("../src/components/usage/UsageSourcesSettings.vue", import.meta.url), "utf8");
const storageTemplate = readFileSync(new URL("../src/components/usage/UsageStorageSettings.vue", import.meta.url), "utf8");
const otelTemplate = readFileSync(new URL("../src/components/usage/UsageOtelSettings.vue", import.meta.url), "utf8");
const pricingTemplate = readFileSync(new URL("../src/components/usage/UsagePricingSettings.vue", import.meta.url), "utf8");
const settingsView = readFileSync(new URL("../src/views/UsageSettings.vue", import.meta.url), "utf8");
function readySettings() {
  return {
    sources: {
      claudeCode: { enabled: true, autoRoots: ["/detected/claude"], roots: ["/history/claude"] },
      codex: { enabled: true, autoRoots: ["/detected/codex"], roots: ["/history/codex"] },
    },
    otelEnabled: true,
    scanIntervalMinutes: 30,
    backfillDays: 90,
    pricing: {
      catalogVersion: "2026-08-09",
      effectiveAt: "2026-08-09T00:00:00Z",
      officialModels: [
        { provider: "anthropic", model: "claude-opus", billingSurface: "messages", region: "global", tier: "standard", value: "anthropic:messages:global:standard:claude-opus" },
        { provider: "anthropic", model: "claude-opus", billingSurface: "messages", region: "global", tier: "priority", value: "anthropic:messages:global:priority:claude-opus" },
      ],
      currentPrices: [{ provider: "anthropic", model: "claude-opus", effectiveAt: "2026-08-09T00:00:00Z", sourceUrl: "https://platform.claude.com/pricing", rates: { input: "3", cacheRead: "0.3", cacheWrite: "3.75", cacheWrite5m: "3.75", cacheWrite1h: "6", output: "15" } }],
      modelAliases: { legacy: "claude-opus" },
      unknownModels: [{ model: "future-model" }],
    },
  };
}

test("删除只传 CursorHub identity，永不包含源文件路径", () => {
  assert.deepEqual(deleteScope(["request:r1", "session:s1"]), { identities: ["request:r1", "session:s1"] });
});

test("Relay 只读，扫描和独立动作命中固定 bridge", () => {
  assert.equal(createUsageSettingsStore({}).settings.otelEnabled, true);
  assert.deepEqual(sourceControl("relay"), { readOnly: true, toggle: null });
  assert.equal(sourceControl("claude").toggle, "UpdateUsageSettings");
  assert.deepEqual([settingMethod("agent"), settingMethod("otel"), settingMethod("price")], ["SetUsageAgentEnabled", "SetUsageOTelEnabled", "CheckUsagePriceCatalogUpdate"]);
  assert.deepEqual(scanRequest("scan"), { sourceIDs: [], mode: "scan" });
  assert.deepEqual(scanRequest("incremental"), { sourceIDs: [], mode: "scan" });
  assert.deepEqual(scanRequest("rebuild_index"), { sourceIDs: [], mode: "rebuild_index" });
});

test("设置页导出会下载 ExportUsage 返回的完整 artifact 并显示进度", () => {
  assert.match(settingsView, /createArtifactLoader\(usageApi\.artifact\)/);
  assert.match(settingsView, /exportArtifacts\.download\(result\.artifact\.id/);
  assert.match(settingsView, /downloadExport/);
  assert.match(settingsView, /exportProgress/);
  assert.match(storageTemplate, /exportProgress/);
});

test("root 归一化保留自动发现和自定义 roots 的标签与唯一值", () => {
  assert.deepEqual(normalizeRoots([" /auto/claude ", "/auto/claude", ""], ["/custom/claude", "/auto/claude"]), {
    auto: ["/auto/claude"], custom: ["/custom/claude"],
  });
});

test("Settings 成功即使 Health 失败也可保存，未加载时拒绝保存", async () => {
  const calls = [];
  const api = {
    settings: async () => readySettings(),
    health: async () => { throw new Error("health unavailable"); },
    saveSettings: async (payload) => { calls.push(payload); return payload; },
  };
  const store = createUsageSettingsStore(api);

  assert.equal(await store.setSourceEnabled("claude", false), null);
  await store.load();
  assert.equal(store.ready, true);
  assert.equal(store.health, null);
  await store.setSourceEnabled("claude", false);

  assert.equal(calls.length, 1);
  assert.equal(calls[0].sources.claudeCode.enabled, false);
  assert.equal("autoRoots" in calls[0].sources.claudeCode, false);
  assert.equal("otelEnabled" in calls[0], false);
});

test("来源更新保留既有历史，relay 没有 setter", async () => {
  const calls = [];
  const store = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(["UpdateUsageSettings", payload]); return payload; },
  });
  await store.load();
  await store.addSourceRoot("codex", "/custom/codex");
  assert.equal(await store.setSourceEnabled("relay", false), null);

  assert.equal(calls.length, 1);
  assert.equal(calls[0][0], "UpdateUsageSettings");
  assert.deepEqual(calls[0][1].sources.codex.roots, ["/history/codex", "/custom/codex"]);
});

test("agent 操作后刷新 health，OTel、价格、扫描、导出和删除各调用唯一入口", async () => {
  const calls = [];
  const api = Object.fromEntries([
    ["setAgentEnabled", (value) => calls.push(["SetUsageAgentEnabled", value])],
    ["setOTelEnabled", (value) => calls.push(["SetUsageOTelEnabled", value])],
    ["checkPriceCatalogUpdate", () => calls.push(["CheckUsagePriceCatalogUpdate"])],
    ["scan", (value) => calls.push(["RunUsageScan", value])],
    ["exportData", (value) => calls.push(["ExportUsage", value])],
    ["remove", (value) => calls.push(["DeleteUsage", value])],
    ["health", () => { calls.push(["GetUsageHealth"]); return { agent: { running: true } }; }],
  ]);
  const store = createUsageSettingsStore(api);
  store.ready = true;

  await store.setAgentEnabled(false);
  await store.setOTelEnabled(false);
  await store.checkPriceCatalogUpdate();
  await store.scan("scan", ["claude-code"]);
  await store.exportCurrent({ range: "7d", timezone: "UTC" });
  await store.deleteIdentities(["request:r1", "/private/log.json"]);

  assert.deepEqual(calls, [
    ["SetUsageAgentEnabled", false], ["GetUsageHealth"], ["SetUsageOTelEnabled", false],
    ["GetUsageHealth"],
    ["CheckUsagePriceCatalogUpdate"], ["RunUsageScan", { sourceIDs: ["claude-code"], mode: "scan" }],
    ["ExportUsage", { filter: { range: "7d", timezone: "UTC" }, format: "json" }],
    ["DeleteUsage", { identities: ["request:r1"] }],
  ]);
});
test("alias 仅能选择 official catalog model，并写入 SettingsUpdate.modelAliases", async () => {
  const calls = [];
  const store = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(payload); return payload; },
  });
  await store.load();

  assert.equal(await store.setModelAlias("legacy", "claude-opus"), null);
  await store.setModelAlias("legacy", "anthropic:messages:global:priority:claude-opus");
  assert.deepEqual(calls[0].modelAliases, { legacy: "anthropic:messages:global:priority:claude-opus" });
});


test("价格检查成功后立即刷新 Settings，失败保留现有价格视图", async () => {
  let version = "old";
  let settingsCalls = 0;
  const store = createUsageSettingsStore({
    settings: async () => { settingsCalls += 1; return { ...readySettings(), pricing: { ...readySettings().pricing, catalogVersion: version } }; },
    health: async () => ({ sources: [], gaps: [] }),
    checkPriceCatalogUpdate: async () => { version = "new"; return { updated: true }; },
  });
  await store.load();
  await store.checkPriceCatalogUpdate();
  assert.equal(store.settings.pricing.catalogVersion, "new");
  assert.equal(settingsCalls, 2);

  const failed = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    checkPriceCatalogUpdate: async () => { throw new Error("offline"); },
  });
  await failed.load();
  await failed.checkPriceCatalogUpdate();
  assert.equal(failed.settings.pricing.catalogVersion, "2026-08-09");
});


test("省略空 roots 时仍可加载，并在保存时只发送可写字段", async () => {
  const calls = [];
  const settings = readySettings();
  settings.sources.claudeCode = { enabled: true };
  settings.sources.codex = { enabled: false };
  const store = createUsageSettingsStore({
    settings: async () => settings, health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(payload); return payload; },
  });
  await store.load();
  await store.setSourceEnabled("claude", false);

  assert.equal(store.ready, true);
  assert.deepEqual(store.settings.sources.claudeCode.roots, []);
  assert.deepEqual(store.settings.sources.claudeCode.autoRoots, []);
  assert.deepEqual(calls[0].sources.claudeCode, { enabled: false, roots: [] });
});

test("缺失必填 Settings 字段不会 ready 或构造降级保存 payload", async () => {
  let saves = 0;
  const store = createUsageSettingsStore({
    settings: async () => ({ sources: { claudeCode: { enabled: true }, codex: { enabled: true } } }),
    health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async () => { saves += 1; },
  });
  assert.equal(await store.load(), null);
  assert.equal(store.ready, false);
  assert.equal(await store.setSourceEnabled("claude", false), null);
  assert.equal(saves, 0);
});

test("串行 mutation 以最新 confirmed state rebase，失败只回滚自身", async () => {
  let resolveFirst;
  const first = new Promise((resolve) => { resolveFirst = resolve; });
  const calls = [];
  const store = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(payload); return calls.length === 1 ? first : payload; },
  });
  await store.load();
  const disable = store.setSourceEnabled("claude", false);
  const addRoot = store.addSourceRoot("claude", "/custom/claude");
  resolveFirst({ ...readySettings(), sources: { ...readySettings().sources, claudeCode: { enabled: false, autoRoots: ["/detected/claude"], roots: ["/history/claude"] } } });
  await Promise.all([disable, addRoot]);
  assert.equal(calls.length, 2);
  assert.equal(calls[1].sources.claudeCode.enabled, false);
  assert.deepEqual(store.settings.sources.claudeCode.roots, ["/history/claude", "/custom/claude"]);
});

test("价格检查后的 Settings 重载失败返回 stale failure，而非成功", async () => {
  let calls = 0;
  const store = createUsageSettingsStore({
    settings: async () => { calls += 1; if (calls === 1) return readySettings(); throw new Error("reload offline"); },
    health: async () => ({ sources: [], gaps: [] }),
    checkPriceCatalogUpdate: async () => ({ updated: true }),
  });
  await store.load();
  assert.equal(await store.checkPriceCatalogUpdate(), null);
  assert.match(store.error, /旧数据/);
});

test("设置组件符合只读 Relay、显式 root 添加、定向确认删除和价格显示契约", () => {
  assert.match(sourcesTemplate, /v-if="source\.readOnly"/);
  assert.doesNotMatch(sourcesTemplate, /<Switch[^>]*:disabled="source\.readOnly/);
  assert.match(sourcesTemplate, /@click="submitRoot\(source\.id\)"/);
  assert.match(storageTemplate, /identities\.join/);
  assert.match(pricingTemplate, /settings\?\.pricing\?\.catalogVersion/);
  assert.match(pricingTemplate, /sourceUrl/);
  assert.match(pricingTemplate, /cacheRead/);
  assert.match(pricingTemplate, /cacheWrite5m/);
  assert.match(pricingTemplate, /USD\/MTok/);
  assert.match(pricingTemplate, /model\?\.value/);
  assert.match(pricingTemplate, /aria-label|<label/);
  assert.match(sourcesTemplate, /aria-label|<label/);
  assert.match(storageTemplate, /aria-label|<label/);
  assert.match(settingsView, /newestHealth\(settingsStore\.health, usageStore\?\.health\)/);
});
test("存储和 OTel 状态只渲染 Health 的稳定 raw contract", () => {
  assert.match(storageTemplate, /databaseBytes/);
  assert.match(storageTemplate, /blobBytes/);
  assert.match(storageTemplate, /ftsBytes/);
  assert.match(storageTemplate, /formatBytes/);
  assert.match(storageTemplate, /storage\?\.location/);
  assert.match(storageTemplate, /formatStorageLocation/);
  assert.match(storageTemplate, /近似快照/);
  assert.equal(JSON.parse(readFileSync(new URL("../src/i18n/locales/en-US.json", import.meta.url), "utf8")).de192e412be46599, "APPROXIMATE SNAPSHOT");
  assert.doesNotMatch(storageTemplate, /databaseSize|blobSize|ftsSize/);
  assert.match(settingsView, /health\.value\?\.storage/);
  assert.doesNotMatch(settingsView, /settingsStore\.settings\?\.storage/);

  assert.match(otelTemplate, /health\?\.agent\?\.receiverReady/);
  assert.match(otelTemplate, /health\?\.agent\?\.fanoutBacklog/);
  assert.match(otelTemplate, /health\?\.agent\?\.fanoutDuplicateRisk/);
  assert.match(otelTemplate, /health\?\.agent\?\.lastSuccessAt/);
  assert.match(otelTemplate, /isObservedAgentHealth/);
  assert.match(otelTemplate, /待重试队列/);
  assert.match(otelTemplate, /最近事件/);
  assert.doesNotMatch(otelTemplate, /health\?\.otel|health\.otel/);
});

test("失败 mutation 仅回滚自身，后续并发动作从 confirmed state 重放", async () => {
  let rejectFirst;
  const first = new Promise((_, reject) => { rejectFirst = reject; });
  const calls = [];
  const store = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(payload); return calls.length === 1 ? first : payload; },
  });
  await store.load();
  const disable = store.setSourceEnabled("claude", false);
  const addRoot = store.addSourceRoot("claude", "/custom/claude");
  rejectFirst(new Error("offline"));
  await Promise.all([disable, addRoot]);

  assert.equal(calls.length, 2);
  assert.equal(calls[1].sources.claudeCode.enabled, true);
  assert.equal(store.settings.sources.claudeCode.enabled, true);
  assert.deepEqual(store.settings.sources.claudeCode.roots, ["/history/claude", "/custom/claude"]);
});

test("同一字段倒序响应按最新 revision 保持最后写入", async () => {
  let resolveFirst;
  const first = new Promise((resolve) => { resolveFirst = resolve; });
  const calls = [];
  const store = createUsageSettingsStore({
    settings: async () => readySettings(), health: async () => ({ sources: [], gaps: [] }),
    saveSettings: async (payload) => { calls.push(payload); return calls.length === 1 ? first : payload; },
  });
  await store.load();
  const disable = store.setSourceEnabled("claude", false);
  const enable = store.setSourceEnabled("claude", true);
  resolveFirst({ ...readySettings(), sources: { ...readySettings().sources, claudeCode: { enabled: false, autoRoots: ["/detected/claude"], roots: ["/history/claude"] } } });
  await Promise.all([disable, enable]);

  assert.equal(calls[1].sources.claudeCode.enabled, true);
  assert.equal(store.settings.sources.claudeCode.enabled, true);
});
