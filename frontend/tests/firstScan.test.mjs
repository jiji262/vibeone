import test from "node:test";
import assert from "node:assert/strict";
import {
  everScanned, FIRST_SCAN_KEY, healthKnown, nextFirstScan, SCAN_DONE, SCAN_RUNNING, SCAN_UNKNOWN, storedFirstScan, storeFirstScan,
} from "../src/state/firstScan.js";

const NEVER = "0001-01-01T00:00:00Z"; // Go 的零值时间
const source = (sourceId, status, lastSuccessAt) => ({ id: sourceId, sourceId, status, lastSuccessAt });

const DONE_AT = "2026-12-25T01:10:06Z";
const settingsOf = (claudeCode, codex) => ({ sources: { claudeCode: { enabled: claudeCode }, codex: { enabled: codex } } });
const BOTH = settingsOf(true, true);

test("扫没扫完过:开着采集的来源都完整扫过一遍才算;Go 的零值时间和「历史归档」不算", () => {
  const claude = source("claude-code", "complete", DONE_AT);
  const codex = source("codex", "complete", DONE_AT);
  const archive = source("vibeone-legacy", "partial", NEVER); // 有些电脑上它每次都扫不完整
  const cases = [
    [[], BOTH, false],
    [[claude, codex, archive], BOTH, true],
    // 没装 Claude Code 的人:那边没有文件,一启动就记成扫完,Codex 才刚开始。
    [[claude], BOTH, false],
    [[claude, source("codex", "failed", NEVER)], BOTH, false],
    [[claude, archive], settingsOf(true, false), true],
    [[], settingsOf(false, false), true],
    [[claude], null, false], // 读不到设置就当两个都开着
  ];
  for (const [sources, settings, expected] of cases) assert.equal(everScanned({ sources }, settings), expected, JSON.stringify([sources, settings]));
  assert.equal(everScanned(null, BOTH), false);
});

test("用量服务没起来、正在转换旧库时不下结论;别的提示不影响", () => {
  const cases = [[null, false], [{ agent: { action: "reconnect" } }, false], [{ agent: { action: "converting" } }, false],
    [{ agent: {} }, true], [{}, true], [{ agent: { action: "restart capture and rescan available history" } }, true]];
  for (const [health, expected] of cases) assert.equal(healthKnown(health), expected, JSON.stringify(health));
});

// 依次喂给它每次读到的情况,看走到哪一步。
const walk = (start, steps) => steps.map((step) => { start = nextFirstScan(start, step); return start; });
const quiet = { scanned: false, scanning: false, idle: false };
const busy = { scanned: false, scanning: true, idle: false };
const settled = { scanned: true, scanning: false, idle: true };

test("第一次扫描:第一轮扫完、来源都记成成功了,任务还在就还没完;连着几次没有任务才算", () => {
  const between = { scanned: true, scanning: true, idle: false };
  assert.deepEqual(walk(SCAN_UNKNOWN, [quiet, busy, between, between, { ...settled, idle: false }, settled, busy]),
    [SCAN_UNKNOWN, SCAN_RUNNING, SCAN_RUNNING, SCAN_RUNNING, SCAN_RUNNING, SCAN_DONE, SCAN_DONE]);
});

test("以前扫完过的人,打开应用时正在扫也直接算扫完;扫完以后不回头", () => {
  assert.deepEqual(walk(SCAN_UNKNOWN, [{ scanned: true, scanning: true, idle: false }, busy]), [SCAN_DONE, SCAN_DONE]);
});

test("从没扫完过、也一直没在扫(没装这些工具、关了采集、扫描失败或暂停)时不会一直等", () => {
  const stopped = { ...quiet, idle: true };
  assert.deepEqual(walk(SCAN_UNKNOWN, [quiet, stopped]), [SCAN_UNKNOWN, SCAN_DONE]);
  assert.deepEqual(walk(SCAN_RUNNING, [quiet, stopped]), [SCAN_RUNNING, SCAN_DONE]);
});

const memory = (data = {}) => ({ data, getItem: (key) => data[key] ?? null, setItem: (key, value) => { data[key] = value; } });

test("记下扫到哪一步:今年没扫完的下次接着算第一次,扫完了以后都算扫完,隔年的「没扫完」不作数", () => {
  const storage = memory();
  assert.equal(storedFirstScan(storage, 2026), SCAN_UNKNOWN);
  storeFirstScan(SCAN_UNKNOWN, storage, 2026);
  assert.deepEqual(storage.data, {}, "还不知道时不写");
  storeFirstScan(SCAN_RUNNING, storage, 2026);
  assert.deepEqual([storedFirstScan(storage, 2026), storedFirstScan(storage, 2027)], [SCAN_RUNNING, SCAN_UNKNOWN]);
  assert.equal(nextFirstScan(storedFirstScan(storage, 2026), { scanned: true, scanning: false, idle: false }), SCAN_RUNNING, "健康状态说最近的扫完了也不提前放行");
  storeFirstScan(SCAN_DONE, storage, 2026);
  assert.deepEqual([storedFirstScan(storage, 2026), storedFirstScan(storage, 2027)], [SCAN_DONE, SCAN_DONE]);
  assert.deepEqual(Object.keys(storage.data), [FIRST_SCAN_KEY]);
});

test("存储用不了时照常工作", () => {
  const blocked = { getItem() { throw new Error("SecurityError"); }, setItem() { throw new Error("QuotaExceededError"); } };
  for (const storage of [null, blocked]) {
    assert.equal(storedFirstScan(storage, 2026), SCAN_UNKNOWN);
    assert.doesNotThrow(() => { storeFirstScan(SCAN_RUNNING, storage, 2026); storeFirstScan(SCAN_DONE, storage, 2026); });
  }
});
