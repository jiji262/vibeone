import test from "node:test";
import assert from "node:assert/strict";
import {
  clientDrifted,
  clientSnapshotBroken,
  clientStatusText,
  clientStatusTone,
  computeHeaderStats,
  driftFieldsText,
  formatActivityText,
} from "../src/state/clientUiSelectors.js";

test("clientDrifted 仅在启用且引擎报告漂移时为真", () => {
  assert.equal(clientDrifted({ enabled: true }, { drift: true }), true);
  assert.equal(clientDrifted({ enabled: false }, { drift: true }), false);
  assert.equal(clientDrifted({ enabled: true }, { drift: false }), false);
  assert.equal(clientDrifted({ enabled: true }, null), false);
});

test("clientSnapshotBroken 直接读取引擎状态,与 enabled 无关", () => {
  assert.equal(clientSnapshotBroken({ snapshotBroken: true }), true);
  assert.equal(clientSnapshotBroken({ snapshotBroken: false }), false);
  assert.equal(clientSnapshotBroken(null), false);
});

test("clientStatusTone 四态优先级:快照损坏 > 漂移 > 健康 > 未接管", () => {
  assert.equal(clientStatusTone({ enabled: false }, null), "idle");
  assert.equal(clientStatusTone({ enabled: true }, {}), "ok");
  assert.equal(clientStatusTone({ enabled: true }, { drift: true }), "warn");
  assert.equal(clientStatusTone({ enabled: true }, { drift: true, snapshotBroken: true }), "danger");
});

test("clientStatusText 与色阶四态一一对应", () => {
  assert.equal(clientStatusText({ enabled: false }, true, null), "可接管");
  assert.equal(clientStatusText({ enabled: false }, false, null), "未检测到本机安装");
  assert.equal(clientStatusText({ enabled: true }, true, {}), "接管中");
  assert.equal(clientStatusText({ enabled: true }, true, { drift: true }), "配置被外部修改");
  assert.equal(clientStatusText({ enabled: true }, true, { snapshotBroken: true }), "快照记录已损坏");
});

test("formatActivityText 按时间跨度分档", () => {
  assert.equal(formatActivityText(0, 1000), "暂无请求");
  assert.equal(formatActivityText(990, 1000), "最近请求 10 秒前");
  assert.equal(formatActivityText(400, 1000), "最近请求 10 分钟前");
  assert.equal(formatActivityText(1000 - 7200, 1000), "最近请求 2 小时前");
});

test("computeHeaderStats 统计已接管/待处理数量", () => {
  const stats = computeHeaderStats(["claude-code", "codex"], {
    "claude-code": { enabled: true },
    codex: { enabled: false },
  });
  assert.deepEqual(stats, { managedCount: 1, pendingCount: 1, totalCount: 2 });
});

test("driftFieldsText 列出漂移明细;没有明细时为空,config.toml 标出缺失或无法解析", () => {
  assert.equal(driftFieldsText(null), "");
  assert.equal(driftFieldsText({ drift: true }), "");
  assert.equal(driftFieldsText({ driftFields: ["ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL"] }), "ANTHROPIC_BASE_URL, ANTHROPIC_MODEL");
  assert.equal(driftFieldsText({ driftFields: ["OPENAI_API_KEY", "config.toml"] }), "OPENAI_API_KEY, config.toml（缺失或无法解析）");
});
