import test from "node:test";
import assert from "node:assert/strict";
import {
  captureLevelLabel,
  coverageText,
  formatDuration,
  formatBytes,
  formatStorageLocation,
  formatFreshness,
  formatMoney,
  formatPercent,
  formatTokens,
  isObservedAgentHealth,
  newestHealth,
} from "../src/state/usageFormat.js";

test("token、金额和时长遵循展示口径", () => {
  assert.equal(formatTokens(1250000), "1.25M");
  assert.equal(formatTokens(null), "—");
  assert.equal(formatMoney(null), "—");
  assert.equal(formatMoney(12.5), "$12.50");
  assert.equal(formatDuration(3661), "1h 1m");
});

test("存储字节使用 raw number 格式化，不接受预格式化或无效值", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(1023), "1023 B");
  assert.equal(formatBytes(1024), "1 KiB");
  assert.equal(formatBytes(1536), "1.5 KiB");
  assert.equal(formatBytes(1572864), "1.5 MiB");
  assert.equal(formatBytes(null), "—");
  assert.equal(formatBytes(-1), "—");
  assert.equal(formatBytes("1 MiB"), "—");
});

test("Health 选择最新快照，断连 agent 与不可信 location 不冒充已知状态", () => {
  const older = { generatedAt: "2026-08-09T09:00:00Z", agent: { running: true, ipcConnected: true } };
  const newer = { generatedAt: "2026-08-09T10:00:00Z", agent: { running: false, ipcConnected: false } };
  assert.equal(newestHealth(older, newer), newer);
  assert.equal(newestHealth(older, null), older);
  assert.equal(isObservedAgentHealth(older), true);
  assert.equal(isObservedAgentHealth(newer), false);
  assert.equal(isObservedAgentHealth({ agent: { running: true } }), false);
  assert.equal(formatStorageLocation("data/usage"), "data/usage");
  assert.equal(formatStorageLocation("/private/user/usage"), "—");
});

test("覆盖率、百分比、新鲜度和 capture level 语义明确", () => {
  assert.equal(formatPercent(0.375), "37.5%");
  assert.equal(coverageText(3, 8), "3/8 (37.5%)");
  assert.equal(coverageText(null, 8), "—");
  assert.equal(formatFreshness("2026-08-09T09:50:00Z", new Date("2026-08-09T10:00:00Z")), "10m ago");
  assert.equal(captureLevelLabel("transport_full"), "完整传输");
  assert.equal(captureLevelLabel("session_only"), "仅会话");
});

test("freshness 对空值、零时间与无效当前时间显示未知", () => {
  assert.equal(formatFreshness(null, new Date("2026-08-09T10:00:00Z")), "—");
  assert.equal(formatFreshness(0, new Date("2026-08-09T10:00:00Z")), "—");
  assert.equal(formatFreshness("1970-01-01T00:00:00.000Z", new Date("2026-08-09T10:00:00Z")), "—");
  assert.equal(formatFreshness("2026-08-09T09:50:00Z", new Date("invalid")), "—");
});
