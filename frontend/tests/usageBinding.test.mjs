import "./wailsSetup.mjs";
import test from "node:test";
import assert from "node:assert/strict";

const expectedUsageServiceMethods = [
  "CheckUsagePriceCatalogUpdate",
  "DeleteUsage",
  "ExportUsage",
  "GetUsageAnnualShare",
  "GetUsageAnnualSummary",
  "GetUsageArtifact",
  "GetUsageCommunityPriceNotice",
  "GetUsageDashboard",
  "GetUsageHealth",
  "GetUsageRequest",
  "GetUsageScanStatus",
  "GetUsageSession",
  "GetUsageSettings",
  "ListUsageDailyRecords",
  "ListUsageRequests",
  "ListUsageSessions",
  "RemoveUsageLegacyDatabase",
  "RunUsageScan",
  "SaveUsageAnnualFile",
  "SaveUsageExport",
  "SearchUsage",
  "SetUsageAgentEnabled",
  "SetUsageOTelEnabled",
  "ShareUsageAnnualReport",
  "StopUsageAnnualShare",
  "StopUsageScan",
  "UpdateUsageCommunityPrices",
  "UpdateUsageSettings",
];

test("生成的 UsageService binding 可导入且只暴露 28 个服务方法", async () => {
  const bindings = await import("../bindings/cursor/internal/bridge/usageservice.js");
  assert.deepEqual(Object.keys(bindings).sort(), expectedUsageServiceMethods);
  for (const method of expectedUsageServiceMethods) assert.equal(typeof bindings[method], "function");
});

test("生成的 Dashboard model 保留已定价费用下限", async () => {
  const { Dashboard } = await import("../bindings/cursor/internal/usage/models.js");
  const dashboard = Dashboard.createFrom({ knownCostMicroUsd: 123 });
  assert.equal(dashboard.knownCostMicroUsd, 123);
});

test("生成的扫描状态 model 保留失败终态", async () => {
  const { ScanSubmission } = await import("../bindings/cursor/internal/usage/service/models.js");
  const submission = ScanSubmission.createFrom({ state: "completed", queueToken: "queue-1", failed: true });
  assert.equal(submission.failed, true);
});

test("生成的 Health model 保留 StorageHealth.approximate 与旧库占用", async () => {
  const { Health, StorageHealth } = await import("../bindings/cursor/internal/usage/models.js");
  const health = Health.createFrom({ storage: { approximate: true, legacyDatabaseBytes: 7 } });
  assert.equal(health.storage instanceof StorageHealth, true);
  assert.equal(health.storage.approximate, true);
  assert.equal(health.storage.legacyDatabaseBytes, 7);
});

test("生成的 PriceCoverage model 带社区价近似的次数与金额", async () => {
  const { PriceCoverage } = await import("../bindings/cursor/internal/usage/models.js");
  const coverage = PriceCoverage.createFrom({});
  assert.equal(coverage.approximateAttempts, 0);
  assert.equal(coverage.approximateCostMicroUsd, 0);
});

test("生成的设置 model 带社区价自动更新开关,价格视图带社区表与三张清单,未定价条目带次数", async () => {
  const { PricingSettingsView, Settings, UnknownModel } = await import("../bindings/cursor/internal/usage/models.js");
  assert.equal("communityPriceAutoUpdate" in Settings.createFrom({}), true);
  const view = PricingSettingsView.createFrom({});
  for (const field of ["communityTable", "communityModels", "priceMismatches", "unknownModels"]) {
    assert.equal(field in view, true, `PricingSettingsView 缺 ${field}`);
  }
  assert.equal(UnknownModel.createFrom({ model: "m" }).count, 0);
});

test("生成的 ScanProgressSnapshot 与 UsageScanProgressPayload 保留进度明细字段", async () => {
  const { ScanProgressSnapshot } = await import("../bindings/cursor/internal/usage/models.js");
  const { UsageScanProgressPayload } = await import("../bindings/cursor/internal/bridge/models.js");
  const snapshot = ScanProgressSnapshot.createFrom({
    sourceId: "codex", discovered: 400, completedCandidates: 0,
    preparedCandidates: 120, imported: 5, pendingWork: true, phase: "preparing",
  });
  assert.equal(snapshot.imported, 5);
  assert.equal(snapshot.pendingWork, true);
  assert.equal(snapshot.phase, "preparing");
  assert.equal(snapshot.preparedCandidates, 120);

  const eventPayload = UsageScanProgressPayload.createFrom({
    sourceID: "codex", completed: 0, prepared: 120, total: 400, pendingWork: true, phase: "preparing",
  });
  assert.equal(eventPayload.prepared, 120);
  assert.equal(eventPayload.pendingWork, true);
});
