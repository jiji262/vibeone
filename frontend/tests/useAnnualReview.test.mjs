import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

const { watch } = await import("vue");
const { readOneYear, useAnnualReview } = await import("../src/composables/useAnnualReview.js");

const NOW = new Date(2026, 11, 23, 12);
const settle = () => new Promise((resolve) => { setTimeout(resolve, 0); });
// 定时器被接管的用例用它等异步读完。
const flush = async () => { for (let turn = 0; turn < 20; turn += 1) await Promise.resolve(); };
const scanningHealth = (sourceId, imported = 7) => ({ agent: {}, scanProgress: [{ sourceId, discovered: 100, completedCandidates: 40, imported }] });
const SCANNING = scanningHealth("claude-code");
const IDLE = { agent: {}, scanProgress: [] };
const emitProgress = (progress) => window._wails.dispatchWailsEvent({ name: "usage:scan-progress", data: { completed: 3, total: 100, ...progress } });
const summaryOf = (year, dates, range = [2026, 2026]) => ({
  year, firstYear: range[0], lastYear: range[1], weekdayHours: [], models: [], tools: [],
  days: dates.map((date) => ({ date, calls: 1, tokens: { input: 5, cacheRead: 0, cacheWrite: 0, output: 0 }, cost: {} })),
});

function setup(overrides = {}) {
  const calls = [];
  const api = {
    annualSummary: async (query) => { calls.push(query); return summaryOf(query.year, [`${query.year}-05-01`]); },
    settings: async () => ({ pricing: {} }),
    health: async () => ({ agent: {} }),
    ...overrides.api,
  };
  let annual;
  const { unmount } = mount({
    setup() {
      annual = useAnnualReview({ api, readCursor: async () => ({ readable: true, days: [] }), clock: () => NOW, ...overrides.options });
      return () => null;
    },
  });
  return { annual, calls, unmount };
}

test("进页面就载入今年,时区与用量页相同", async () => {
  const { annual, calls, unmount } = setup();
  assert.equal(annual.loading.value, true);
  await settle();
  assert.deepEqual(calls, [{ year: 2026, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone }]);
  assert.equal(annual.review.value.days.length, 1);
  assert.equal(annual.review.value.until, "2026-12-23");
  assert.deepEqual([annual.loading.value, annual.error.value, annual.empty.value], [false, "", false]);
  unmount();
});

test("默认年份没有记录时,自动换成最近有记录的一年", async () => {
  const asked = [];
  const { annual, unmount } = setup({ api: {
    annualSummary: async ({ year }) => { asked.push(year); return summaryOf(year, year === 2025 ? ["2025-03-01"] : [], [2024, 2025]); },
  } });
  await settle();
  assert.deepEqual(asked, [2026, 2025]);
  assert.equal(annual.year.value, 2025);
  assert.deepEqual(annual.years.value, [2025, 2024]);
  unmount();
});

test("只要这一年时不退到别的年份,也就不多读一遍", async () => {
  const asked = [];
  const { review } = await readOneYear(2026, {
    api: { annualSummary: async ({ year }) => { asked.push(year); return summaryOf(year, [], [2024, 2025]); }, settings: async () => ({}) },
    readCursor: async () => ({ readable: true, days: [] }), clock: () => NOW,
  });
  assert.deepEqual([asked, review.year, review.days], [[2026], 2026, []]);
});

test("什么记录都没有时是空的一年,不是错误", async () => {
  const { annual, unmount } = setup({ api: { annualSummary: async ({ year }) => summaryOf(year, [], [0, 0]) } });
  await settle();
  assert.deepEqual([annual.empty.value, annual.error.value, annual.years.value.length], [true, "", 0]);
  unmount();
});

test("Cursor 历史读不出来:照常出回顾,并标明不含 Cursor", async () => {
  const { annual, unmount } = setup({ options: { readCursor: async () => ({ readable: false, days: [] }) } });
  await settle();
  assert.equal(annual.cursorReadable.value, false);
  assert.equal(annual.review.value.days.length, 1);
  unmount();
});

test("账本或价格读不出来就是错误,重试成功后恢复", async () => {
  let broken = true;
  const { annual, unmount } = setup({ api: {
    settings: async () => { if (broken) throw new Error("读不出来"); return { pricing: {} }; },
  } });
  await settle();
  assert.equal(annual.error.value, "读不出来");
  assert.equal(annual.review.value, null);
  broken = false;
  await annual.load();
  assert.equal(annual.error.value, "");
  assert.equal(annual.review.value.days.length, 1);
  unmount();
});

test("旧用量库还在转换时报转换中,转完自动重新载入", async (context) => {
  context.mock.timers.enable({ apis: ["setInterval"] });
  let converting = true;
  const { annual, unmount } = setup({ api: {
    annualSummary: async ({ year }) => { if (converting) throw new Error("converting"); return summaryOf(year, ["2026-05-01"]); },
    health: async () => ({ agent: { action: converting ? "converting" : "" } }),
  } });
  await settle();
  assert.equal(annual.converting.value, true);
  converting = false;
  context.mock.timers.tick(3000);
  await settle();
  await settle();
  assert.equal(annual.converting.value, false);
  assert.equal(annual.review.value.days.length, 1);
  unmount();
});

test("连着换两次年份,后到的旧结果不会盖掉新的", async () => {
  const waiting = new Map();
  const { annual, unmount } = setup({ api: {
    annualSummary: ({ year }) => (year === 2026
      ? Promise.resolve(summaryOf(2026, ["2026-05-01"], [2024, 2026]))
      : new Promise((resolve) => { waiting.set(year, () => resolve(summaryOf(year, [`${year}-05-01`], [2024, 2026]))); })),
  } });
  await settle();
  void annual.load(2024);
  void annual.load(2025);
  waiting.get(2025)();
  await settle();
  waiting.get(2024)();
  await settle();
  assert.equal(annual.year.value, 2025);
  assert.equal(annual.review.value.year, 2025);
  unmount();
});

// 依次给出每一次读到的健康状态(每次隔五秒),记下读完后页面还说不说在扫描、一共读了几遍。
async function playScan(context, rounds) {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let round = 0;
  const { annual, calls, unmount } = setup({ api: { health: async () => rounds[round] ?? Promise.reject(new Error("读不到")) } });
  const seen = [];
  for (; round < rounds.length; round += 1) {
    if (round > 0) context.mock.timers.tick(5000);
    await flush();
    seen.push([annual.scanning.value, calls.length]);
  }
  unmount();
  return seen;
}

test("历史还在扫描时标出来并每五秒重读,连着两次没在扫才停;例行的无变化扫描不算在扫", async (context) => {
  const routine = scanningHealth("claude-code", 0);
  assert.deepEqual(await playScan(context, [SCANNING, SCANNING, routine, routine, routine]),
    [[true, 1], [true, 2], [true, 3], [false, 4], [false, 4]]);
});

test("一个来源扫完、下一个还没报进度时,不当作扫完", async (context) => {
  assert.deepEqual(await playScan(context, [SCANNING, IDLE, scanningHealth("codex"), IDLE, IDLE, IDLE]),
    [[true, 1], [true, 2], [true, 3], [true, 4], [false, 5], [false, 5]]);
});

test("健康状态一时读不到,不当作扫完", async (context) => {
  const unreachable = { agent: { action: "reconnect" } };
  assert.deepEqual(await playScan(context, [SCANNING, null, unreachable, unreachable, IDLE, IDLE, IDLE]),
    [[true, 1], [true, 2], [true, 3], [true, 4], [true, 5], [false, 6], [false, 6]]);
});

test("打开页面时没在扫,之后收到扫描进度就开始重读", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let health = IDLE;
  const { annual, calls, unmount } = setup({ api: { health: async () => health } });
  await flush();
  emitProgress({ sourceID: "codex", imported: 0 });
  emitProgress({ sourceID: "codex", imported: 5, completed: 100, status: "complete" });
  context.mock.timers.tick(60_000);
  await flush();
  assert.deepEqual([annual.scanning.value, calls.length], [false, 1], "例行扫描和收尾的事件不触发重读");
  health = scanningHealth("codex");
  emitProgress({ sourceID: "codex", imported: 5 });
  assert.equal(annual.scanning.value, true);
  context.mock.timers.tick(4000);
  emitProgress({ sourceID: "codex", imported: 9 });
  context.mock.timers.tick(1000);
  await flush();
  assert.equal(calls.length, 2, "进度每秒都来,不能把重读一直往后推");
  unmount();
});

test("读一遍比五秒还久时,扫描事件不会让后一遍作废前一遍", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const waiting = [];
  const { annual, unmount } = setup({ api: {
    annualSummary: ({ year }) => new Promise((resolve) => { waiting.push(() => resolve(summaryOf(year, ["2026-05-01"]))); }),
    health: async () => SCANNING,
  } });
  for (let second = 0; second < 20; second += 1) {
    emitProgress({ sourceID: "claude-code", imported: second + 1 });
    context.mock.timers.tick(1000);
    await flush();
  }
  assert.equal(waiting.length, 1, "这一遍还没读完,不能另起一遍");
  waiting[0]();
  await flush();
  assert.equal(annual.review.value?.days.length, 1);
  context.mock.timers.tick(4999);
  assert.equal(waiting.length, 1);
  context.mock.timers.tick(1);
  assert.equal(waiting.length, 2, "读完之后隔五秒再读下一遍");
  unmount();
});

test("重读排着队时换年份,不会冒出来作废正在读的这一年", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const asked = [];
  const { annual, unmount } = setup({ api: {
    annualSummary: ({ year }) => { asked.push(year); return year === 2026 ? summaryOf(year, ["2026-05-01"], [2024, 2026]) : new Promise(() => {}); },
    health: async () => SCANNING,
  } });
  await flush();
  context.mock.timers.tick(4000);
  void annual.load(2024);
  context.mock.timers.tick(60_000);
  await flush();
  assert.deepEqual(asked, [2026, 2024]);
  unmount();
});

test("第一次没读出来,扫描期间重读成功后错误提示要消失", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let broken = true;
  const { annual, unmount } = setup({ api: {
    annualSummary: async ({ year }) => { if (broken) throw new Error("读不出来"); return summaryOf(year, ["2026-05-01"]); },
    health: async () => SCANNING,
  } });
  await flush();
  assert.equal(annual.error.value, "读不出来");
  broken = false;
  emitProgress({ sourceID: "claude-code", imported: 5 });
  context.mock.timers.tick(5000);
  await flush();
  assert.deepEqual([annual.error.value, annual.review.value?.days.length], ["", 1]);
  unmount();
});

test("扫描期间的重读不打扰:不转圈;读失败了留着正在看的这份,过五秒再试", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let days = ["2026-05-01"];
  const { annual, unmount } = setup({ api: {
    annualSummary: async ({ year }) => { if (!days) throw new Error("读不出来"); return summaryOf(year, days); },
    health: async () => SCANNING,
  } });
  await flush();
  const turns = [];
  watch(annual.loading, (value) => { turns.push(value); }, { flush: "sync" });
  days = null;
  context.mock.timers.tick(5000);
  await flush();
  assert.deepEqual([annual.error.value, annual.review.value?.days.length], ["", 1]);
  days = ["2026-05-01", "2026-05-02"];
  context.mock.timers.tick(5000);
  await flush();
  assert.equal(annual.review.value.days.length, 2);
  assert.deepEqual(turns, [], "loading 一变,年份下拉就会灰一下");
  unmount();
});

test("默认年份后来扫出了记录就换回去;自己选的年份不换", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let thisYear = [];
  const { annual, unmount } = setup({ api: {
    annualSummary: async ({ year }) => summaryOf(year, year === 2026 ? thisYear : [`${year}-03-01`], [2024, thisYear.length ? 2026 : 2025]),
    health: async () => SCANNING,
  } });
  await flush();
  assert.equal(annual.year.value, 2025);
  thisYear = ["2026-05-01"];
  context.mock.timers.tick(5000);
  await flush();
  assert.equal(annual.year.value, 2026);
  void annual.load(2024);
  await flush();
  context.mock.timers.tick(5000);
  await flush();
  void annual.load();
  await flush();
  assert.equal(annual.year.value, 2024);
  unmount();
});

test("离开页面后不再重读,也不再理会扫描进度", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  for (const health of [SCANNING, IDLE]) {
    const { calls, unmount } = setup({ api: { health: async () => health } });
    await flush();
    unmount();
    emitProgress({ sourceID: "codex", imported: 5 });
    context.mock.timers.tick(60_000);
    await flush();
    assert.equal(calls.length, 1);
  }
});
