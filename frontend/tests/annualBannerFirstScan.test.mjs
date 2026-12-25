import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { answerOf, BOTH, emit, flush, healthOf, memory, settingsOf, setup, USUAL } from "./annualBannerHarness.mjs";

const { ANNUAL_BANNER_KEY } = await import("../src/state/annualBanner.js");
const { FIRST_SCAN_KEY } = await import("../src/state/firstScan.js");

test("第一次使用:一打开就提示扫完再看,列文件时还没有进度也一样;两轮都扫完才读年轮", async (context) => {
  const healths = [healthOf({}, { scanning: true })];
  const view = setup(context, [answerOf(2026, 7)], { healths });
  await flush();
  assert.deepEqual([view.shown()[0], view.banner.row.value], ["waiting", null]);
  assert.deepEqual(view.storage.data, { [FIRST_SCAN_KEY]: "2026" });
  healths[0] = healthOf({}, { progress: ["claude-code", 40, 100, 30] });
  emit("claude-code", 41, 100, { imported: 30 });
  await flush();
  assert.deepEqual([view.banner.row.value.label, view.banner.row.value.percent], ["Claude Code", 41], "进度跟着事件走,不用等五秒");

  // 第一轮扫完了,第二轮(90 天以前的)还在列文件:来源都记成成功,也没有进度,但任务还在。
  healths[0] = healthOf(BOTH, { scanning: true });
  await view.wait(60);
  assert.deepEqual([view.shown()[0], view.asked.length], ["waiting", 0], "没扫完之前不读全年的账本");
  assert.equal(view.banner.row.value.percent, 41, "没有进度可报时留着上一次的");
  healths[0] = USUAL;
  await view.wait(12);
  assert.deepEqual([view.shown(), view.asked.length, view.storage.data], [["ready", 7], 1, { [FIRST_SCAN_KEY]: "done" }]);
  view.finish();
});

test("没装 Claude Code、只有 Codex 在扫的新用户也要提示;关掉采集的来源不用等它", async (context) => {
  const onlyClaudeDone = healthOf({ "claude-code": true }, { progress: ["codex", 10, 5000, 10] });
  const fresh = setup(context, [answerOf(2026, 7)], { healths: [onlyClaudeDone] });
  await flush();
  assert.equal(fresh.shown()[0], "waiting");
  fresh.finish();
  const codexOff = setup(context, [answerOf(2026, 7)], { healths: [onlyClaudeDone], settings: settingsOf(true, false) });
  await flush();
  assert.deepEqual(codexOff.shown(), ["ready", 7]);
  codexOff.finish();
});

test("第一次没扫完就退出:下次打开第一帧就接着提示,健康状态说最近的扫完了也不提前放行", async (context) => {
  const healths = [healthOf(BOTH, { scanning: true })];
  const view = setup(context, [answerOf(2026, 7)], { healths, storage: memory({ [FIRST_SCAN_KEY]: "2026" }) });
  assert.equal(view.shown()[0], "waiting");
  await view.wait(30);
  assert.deepEqual([view.shown()[0], view.asked.length], ["waiting", 0]);
  healths[0] = USUAL;
  await view.wait(12);
  assert.deepEqual(view.shown(), ["ready", 7]);
  view.finish();
});

test("隔了一年的「没扫完」不作数:早就扫完的人不会再看到提示", async (context) => {
  const healths = [healthOf(BOTH, { progress: ["codex", 3, 400, 0] })];
  const view = setup(context, [answerOf(2027, 7)], { healths, storage: memory({ [FIRST_SCAN_KEY]: "2026" }), now: new Date(2027, 11, 5) });
  assert.deepEqual(view.shown(), ["", 0]);
  await flush();
  assert.deepEqual(view.shown(), ["ready", 7]);
  view.finish();
});

test("有个来源永远扫不成功的人,只在第一次看到提示,以后每次启动都不再看到", async (context) => {
  const storage = memory();
  const stuck = { "claude-code": true, codex: false };
  const healths = [healthOf(stuck, { progress: ["codex", 3, 400, 2] })];
  const first = setup(context, [answerOf(2026, 7)], { healths, storage });
  await flush();
  assert.equal(first.shown()[0], "waiting");
  healths[0] = healthOf(stuck);
  await first.wait(12);
  assert.deepEqual(first.shown(), ["ready", 7]);
  first.finish();
  delete storage.data[ANNUAL_BANNER_KEY];
  const next = setup(context, [answerOf(2026, 7)], { healths: [healthOf(stuck, { progress: ["codex", 3, 400, 2] })], storage });
  await flush();
  assert.deepEqual(next.shown(), ["ready", 7]);
  next.finish();
});

test("第一次扫描被暂停、失败,或者根本没有东西可扫时,不会一直让人等", async (context) => {
  const cases = [
    [healthOf({ "claude-code": false }), answerOf(2026, 3), ["ready", 3]], // 暂停或失败:先给已经读到的
    [USUAL, answerOf(2026, 0), ["", 0]], // 没装这些工具
    [healthOf({}), answerOf(2026, 0), ["", 0]],
  ];
  for (const [after, answer, expected] of cases) {
    const healths = [healthOf({}, { progress: ["claude-code", 40, 100, 1] })];
    const view = setup(context, [answer], { healths });
    await flush();
    assert.equal(view.shown()[0], "waiting");
    healths[0] = after;
    await view.wait(20);
    assert.deepEqual(view.shown(), expected);
    const checks = view.checks();
    await view.wait(60);
    assert.equal(view.checks(), checks, "有了结论就不再一直问");
    view.finish();
  }
});

test("不提示的页面在第一次扫描时先不显示,扫完自己出现", async (context) => {
  const healths = [healthOf({}, { progress: ["codex", 1, 9, 1] })];
  const view = setup(context, [answerOf(2026, 7)], { healths, waiting: false });
  await flush();
  assert.deepEqual(view.shown(), ["", 0]);
  healths[0] = USUAL;
  await view.wait(12);
  assert.deepEqual(view.shown(), ["ready", 7]);
  view.finish();
});

test("用量服务起不来、正在转换旧库时不显示也不说在扫,好了之后自己出现;不管之前走到哪一步", async (context) => {
  const down = [{ agent: { action: "reconnect" }, sources: [], gaps: [] }, { agent: { action: "converting" }, sources: [], gaps: [] }, () => { throw new Error("超时"); }];
  for (const answer of down) {
    for (const stored of [{}, { [FIRST_SCAN_KEY]: "2026" }, { [FIRST_SCAN_KEY]: "done" }]) {
      const healths = [answer];
      let readable = false;
      const view = setup(context, [() => { if (!readable) throw new Error("读不出来"); return answerOf(2026, 5); }], { healths, storage: memory(stored) });
      await view.wait(30);
      assert.deepEqual(view.shown(), ["", 0], JSON.stringify(stored));
      healths[0] = USUAL;
      readable = true;
      await view.wait(15);
      assert.deepEqual(view.shown(), ["ready", 5], JSON.stringify(stored));
      view.finish();
    }
  }
});
