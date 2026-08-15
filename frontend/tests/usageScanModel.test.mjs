import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createScanTracker, formatEta, scanSkeletonActive } from "../src/state/usageScanModel.js";

test("速率经 EMA 平滑并给出 ETA;完成的 source 不出行", () => {
  let clock = 0;
  const tracker = createScanTracker(() => clock);
  let rows = tracker.update({ "claude-code": { completed: 100, total: 5000 } });
  assert.equal(rows.length, 1);
  assert.equal(rows[0].etaText, ""); // 单点无速率

  clock = 10_000;
  rows = tracker.update({ "claude-code": { completed: 200, total: 5000 } });
  assert.equal(rows[0].percent, 4);
  assert.match(rows[0].etaText, /剩余约 \d+ 分钟/); // 10 文件/s → 480s

  rows = tracker.update({ "claude-code": { completed: 5000, total: 5000 } });
  assert.equal(rows.length, 0);
});

test("多 source 各自独立计数与标签", () => {
  const tracker = createScanTracker(() => 0);
  const rows = tracker.update({
    "claude-code": { completed: 1, total: 10 },
    codex: { completed: 2, total: 20 },
  });
  assert.deepEqual(rows.map((row) => row.label).sort(), ["Claude Code", "Codex"]);
});

test("ETA 文案分档", () => {
  assert.equal(formatEta(30), "剩余不到 2 分钟");
  assert.equal(formatEta(600), "剩余约 10 分钟");
  assert.equal(formatEta(4500), "剩余约 1 小时 15 分钟");
  assert.equal(formatEta(0), "");
});

test("骨架只在扫描中且 KPI 全为 — 时出现", () => {
  const scanning = [{ sourceID: "codex" }];
  const emptyKpis = [[{ value: "—" }, { value: "—" }]];
  const someData = [[{ value: "$1.00" }, { value: "—" }]];
  assert.equal(scanSkeletonActive(scanning, emptyKpis), true);
  assert.equal(scanSkeletonActive(scanning, someData), false);
  assert.equal(scanSkeletonActive([], emptyKpis), false);
});
