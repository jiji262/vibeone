import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import {
  createManualScanController,
  createScanTracker,
  formatEta,
  mergeScanSources,
  scanButtonText,
  scanSkeletonActive,
  scanStateActive,
  scanSubmissionState,
  visibleScanRows,
} from "../src/state/usageScanModel.js";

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

test("legacy 采集器 source id 被标注为「历史归档」", () => {
  // 标签表必须认得 Go 侧 legacy collector 的 source id,否则该行会退化成裸 id。
  const tracker = createScanTracker(() => 0);
  const rows = tracker.update({ "vibeone-legacy": { completed: 1, total: 10 } });
  assert.deepEqual(rows.map((row) => row.label), ["历史归档"]);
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
  assert.deepEqual(mergeScanSources({}, {}), {}); // 非数组输入安全忽略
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

test("手动扫描始终显示纯跳过进度;后台扫描仍保持静默", () => {
  const pureSkip = [{ sourceID: "claude-code", imported: 0, lastError: "" }];
  const importing = [{ sourceID: "claude-code", imported: 3, lastError: "" }];
  const failing = [{ sourceID: "claude-code", imported: 0, lastError: "boom" }];
  assert.deepEqual(visibleScanRows(pureSkip, false), []);
  assert.equal(visibleScanRows(importing, false).length, 1);
  assert.equal(visibleScanRows(failing, false).length, 1);
  assert.equal(visibleScanRows(pureSkip, true).length, 1); // 骨架期(首扫)仍显示
  assert.equal(visibleScanRows(pureSkip, false, true).length, 1); // 用户主动点击后不能静默
});

test("扫描提交响应驱动明确的按钮状态", () => {
  assert.deepEqual(scanSubmissionState({ state: "running", queueToken: " queue-1 " }), {
    state: "running", queueToken: "queue-1", failed: false,
  });
  assert.deepEqual(scanSubmissionState({ state: "completed", queueToken: "queue-2", failed: true }), {
    state: "completed", queueToken: "queue-2", failed: true,
  });
  assert.equal(scanSubmissionState({ state: "unknown", queueToken: "queue-1" }), null);
  assert.equal(scanSubmissionState({ state: "queued", queueToken: "" }), null);
  assert.equal(scanStateActive("submitting"), true);
  assert.equal(scanStateActive("queued"), true);
  assert.equal(scanStateActive("running"), true);
  assert.equal(scanStateActive("completed"), false);
  assert.equal(scanButtonText("submitting"), "正在提交");
  assert.equal(scanButtonText("queued"), "等待扫描");
  assert.equal(scanButtonText("running"), "扫描中");
  assert.equal(scanButtonText("completed"), "立即扫描");
});

function fakeTimers() {
  let nextID = 0;
  const pending = new Map();
  return {
    setTimeout(callback, delay) {
      const id = ++nextID;
      pending.set(id, { callback, delay });
      return id;
    },
    clearTimeout(id) { pending.delete(id); },
    count() { return pending.size; },
    nextDelay() { return pending.values().next().value?.delay ?? null; },
    async fireNext() {
      const [id, item] = pending.entries().next().value || [];
      if (!item) return null;
      pending.delete(id);
      return item.callback();
    },
  };
}

test("手动扫描控制器从提交态持续轮询到成功终态", async () => {
  const timers = fakeTimers();
  const states = [];
  const settled = [];
  const statuses = [
    { state: "running", queueToken: "queue-1" },
    { state: "completed", queueToken: "queue-1" },
  ];
  const controller = createManualScanController({
    api: {
      scan: async () => ({ state: "running", queueToken: "queue-1" }),
      scanStatus: async () => statuses.shift(),
      stopScan: async () => true,
    },
    request: () => ({ sourceIDs: [], mode: "scan" }),
    timers,
    onChange: (state) => states.push(state),
    onSettled: (result) => settled.push(result),
  });

  await controller.start();
  assert.equal(controller.snapshot().status, "running");
  assert.equal(controller.snapshot().busy, false);
  assert.equal(timers.count(), 1);
  assert.equal(timers.nextDelay(), 800);
  await timers.fireNext();
  assert.equal(controller.snapshot().status, "running");
  assert.equal(timers.nextDelay(), 1000);
  await timers.fireNext();
  assert.deepEqual(settled, [{ failed: false }]);
  assert.deepEqual(controller.snapshot(), { busy: false, paused: false, status: "", error: "" });
  assert.ok(states.some((state) => state.status === "submitting"));
});

test("失败终态不伪装成成功，并刷新为可重试状态", async () => {
  const timers = fakeTimers();
  const settled = [];
  const controller = createManualScanController({
    api: {
      scan: async () => ({ state: "running", queueToken: "queue-failed" }),
      scanStatus: async () => ({ state: "completed", queueToken: "queue-failed", failed: true }),
      stopScan: async () => true,
    },
    request: () => ({ sourceIDs: [], mode: "scan" }),
    timers,
    onSettled: (result) => settled.push(result),
  });

  await controller.start();
  await timers.fireNext();
  assert.deepEqual(settled, [{ failed: true }]);
  assert.equal(controller.snapshot().status, "");
  assert.match(controller.snapshot().error, /扫描未能完成/);
  assert.equal(scanStateActive(controller.snapshot().status), false);
});

test("状态查询短暂失败会重试，连续三次失败才退出运行态", async () => {
  const timers = fakeTimers();
  let calls = 0;
  const controller = createManualScanController({
    api: {
      scan: async () => ({ state: "running", queueToken: "queue-retry" }),
      scanStatus: async () => { calls += 1; throw new Error("status offline"); },
      stopScan: async () => true,
    },
    request: () => ({ sourceIDs: [], mode: "scan" }),
    timers,
  });

  await controller.start();
  await timers.fireNext();
  assert.equal(controller.snapshot().status, "running");
  assert.equal(timers.nextDelay(), 1500);
  await timers.fireNext();
  assert.equal(controller.snapshot().status, "running");
  await timers.fireNext();
  assert.equal(calls, 3);
  assert.equal(controller.snapshot().status, "");
  assert.equal(controller.snapshot().error, "status offline");
  assert.equal(timers.count(), 0);
});

test("暂停后继续会立即离开暂停态，提交失败则恢复暂停且 dispose 清轮询", async () => {
  const timers = fakeTimers();
  const states = [];
  let failSubmission = true;
  const controller = createManualScanController({
    api: {
      scan: async () => {
        if (failSubmission) throw new Error("submit failed");
        return { state: "running", queueToken: "queue-2" };
      },
      scanStatus: async () => ({ state: "running", queueToken: "queue-2" }),
      stopScan: async () => true,
    },
    request: () => ({ sourceIDs: [], mode: "scan" }),
    timers,
    onChange: (state) => states.push(state),
  });

  await controller.pause();
  assert.equal(controller.snapshot().paused, true);
  await controller.start();
  assert.equal(controller.snapshot().paused, true);
  assert.equal(controller.snapshot().error, "submit failed");
  assert.ok(states.some((state) => state.status === "submitting" && state.paused === false));

  failSubmission = false;
  await controller.start();
  assert.equal(controller.snapshot().paused, false);
  assert.equal(controller.snapshot().status, "running");
  assert.equal(timers.count(), 1);
  controller.dispose();
  assert.equal(timers.count(), 0);
});
