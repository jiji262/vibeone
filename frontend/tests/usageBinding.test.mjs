import "./wailsSetup.mjs";
import test from "node:test";
import assert from "node:assert/strict";

const expectedUsageServiceMethods = [
  "CheckUsagePriceCatalogUpdate",
  "DeleteUsage",
  "ExportUsage",
  "GetUsageArtifact",
  "GetUsageDashboard",
  "GetUsageHealth",
  "GetUsageRequest",
  "GetUsageSession",
  "GetUsageSettings",
  "ListUsageDailyRecords",
  "ListUsageRequests",
  "ListUsageSessions",
  "RunUsageScan",
  "SearchUsage",
  "SetUsageAgentEnabled",
  "SetUsageOTelEnabled",
  "StopUsageScan",
  "UpdateUsageSettings",
];

test("生成的 UsageService binding 可导入且只暴露 18 个服务方法", async () => {
  const bindings = await import("../bindings/cursor/internal/bridge/usageservice.js");
  assert.deepEqual(Object.keys(bindings).sort(), expectedUsageServiceMethods);
  for (const method of expectedUsageServiceMethods) assert.equal(typeof bindings[method], "function");
});

test("生成的 Health model 保留 StorageHealth.approximate", async () => {
  const { Health, StorageHealth } = await import("../bindings/cursor/internal/usage/models.js");
  const health = Health.createFrom({ storage: { approximate: true } });
  assert.equal(health.storage instanceof StorageHealth, true);
  assert.equal(health.storage.approximate, true);
});
