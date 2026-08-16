import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createScanTracker, formatEta, mergeScanSources, scanSkeletonActive, visibleScanRows } from "../src/state/usageScanModel.js";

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

test("Health 快照与事件流合并:无事件时快照立横幅,同 source 取更大的 completed", () => {
  const fromSnapshotOnly = mergeScanSources({}, [
    { sourceId: "claude-code", discovered: 9000, completedCandidates: 1405 },
  ]);
  assert.deepEqual(fromSnapshotOnly, { "claude-code": { completed: 1405, total: 9000, imported: 0 } });

  const merged = mergeScanSources(
    { "claude-code": { completed: 1500, total: 9000 } },
    [{ sourceId: "claude-code", discovered: 9000, completedCandidates: 1405 }],
  );
  assert.equal(merged["claude-code"].completed, 1500); // 事件流领先时不回退
});

test("imported 从事件流透传到展示行;快照合并保留事件侧 imported", () => {
  const tracker = createScanTracker(() => 0);
  const merged = mergeScanSources(
    { "claude-code": { completed: 10, total: 100, imported: 7 } },
    [{ sourceId: "claude-code", discovered: 100, completedCandidates: 50 }],
  );
  assert.equal(merged["claude-code"].completed, 50); // 快照 completed 更大,采纳
  assert.equal(merged["claude-code"].imported, 7); // 但 imported 只有事件流有,保留
  const rows = tracker.update(merged);
  assert.equal(rows[0].imported, 7);
});

test("纯跳过型扫描不出横幅行;首扫骨架期照常显示;错误行保留", () => {
  const pureSkip = [{ sourceID: "claude-code", imported: 0, lastError: "" }];
  const importing = [{ sourceID: "claude-code", imported: 3, lastError: "" }];
  const failing = [{ sourceID: "claude-code", imported: 0, lastError: "boom" }];
  assert.deepEqual(visibleScanRows(pureSkip, false), []);
  assert.equal(visibleScanRows(importing, false).length, 1);
  assert.equal(visibleScanRows(failing, false).length, 1);
  assert.equal(visibleScanRows(pureSkip, true).length, 1); // 骨架期(首扫)仍显示
});
