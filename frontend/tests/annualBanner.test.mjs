import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { answerOf, BOTH, DECEMBER, emit, flush, healthOf, memory, setup, USUAL } from "./annualBannerHarness.mjs";

const { ANNUAL_BANNER_KEY, bannerYear, closeBanner } = await import("../src/state/annualBanner.js");

const blocked = { getItem() { throw new Error("SecurityError"); }, setItem() { throw new Error("QuotaExceededError"); } };

test("横幅只在十二月和一月出现;一月里说的是刚过去的一年", () => {
  const years = Array.from({ length: 12 }, (_, month) => bannerYear(new Date(2026, month, 15), memory()));
  assert.deepEqual(years, [2025, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2026]);
});

test("关掉以后,这一年的不再出现,跨到一月也一样;明年年底照常出现", () => {
  const storage = memory();
  closeBanner(2026, storage);
  assert.deepEqual(storage.data, { [ANNUAL_BANNER_KEY]: "2026" });
  assert.equal(bannerYear(DECEMBER, storage), 0);
  assert.equal(bannerYear(new Date(2027, 0, 9), storage), 0);
  assert.equal(bannerYear(new Date(2027, 11, 1), storage), 2027);
});

test("存储读不到、写不进时照常出现,不报错", () => {
  for (const storage of [null, blocked]) {
    assert.equal(bannerYear(DECEMBER, storage), 2026);
    assert.doesNotThrow(() => closeBanner(2026, storage));
  }
});

test("扫完过的人:读到这一年的记录就出现,正在做例行扫描也一样", async (context) => {
  for (const healths of [[USUAL], [healthOf(BOTH, { progress: ["codex", 3, 400, 9] })]]) {
    const view = setup(context, [answerOf(2026, 5)], { healths });
    assert.deepEqual(view.shown(), ["", 0], "没读完之前不占地方");
    await flush();
    assert.deepEqual([view.shown(), view.asked], [["ready", 5], [2026]]);
    view.finish();
  }
});

test("不在年底或已经关掉时什么都不读,扫描事件来了也不理", async (context) => {
  for (const options of [{ now: new Date(2026, 5, 1) }, { storage: memory({ [ANNUAL_BANNER_KEY]: "2026" }) }]) {
    const view = setup(context, [answerOf(2026, 5)], options);
    emit("codex", 3, 100);
    await view.wait(20);
    assert.deepEqual([view.shown(), view.asked, view.checks()], [["", 0], [], 0]);
    view.finish();
  }
});

test("这一年没有记录、读不出来时都不出现", async (context) => {
  for (const answer of [answerOf(2026, 0), () => { throw new Error("本机用量服务没有响应"); }]) {
    const view = setup(context, [answer]);
    await flush();
    assert.deepEqual(view.shown(), ["", 0]);
    view.finish();
  }
});

test("例行扫描收尾后重读一次,扫描中不读;重读失败留着原来的数字", async (context) => {
  const healths = [USUAL];
  const view = setup(context, [answerOf(2026, 5), answerOf(2026, 8), () => { throw new Error("超时"); }], { healths });
  await flush();
  for (const [expected, asked] of [[8, 2], [8, 3]]) {
    healths[0] = healthOf(BOTH, { progress: ["codex", 3, 400, 9] });
    emit("codex", 3, 400);
    await view.wait(20);
    assert.equal(view.asked.length, asked - 1, "扫描中不读");
    assert.equal(view.shown()[0], "ready", "扫过的人不会看到「扫完再看」");
    healths[0] = USUAL;
    await view.wait(10);
    assert.deepEqual([view.shown(), view.asked.length], [["ready", expected], asked]);
  }
  view.finish();
});

test("离开再回来时先用上次读到的,第一帧就在,不等新的读完", async (context) => {
  const first = setup(context, [answerOf(2026, 5)]);
  await flush();
  first.leave();
  let answer;
  const again = setup(context, [() => new Promise((resolve) => { answer = resolve; })]);
  assert.deepEqual(again.shown(), ["ready", 5]);
  await flush();
  answer(answerOf(2026, 6));
  await flush();
  assert.deepEqual(again.shown(), ["ready", 6]);
  again.finish();
});

test("还没读完就关掉,读完了也不再冒出来;还没读完就离开,结果留给下一次", async (context) => {
  for (const [closing, kept] of [[true, ["", 0]], [false, ["ready", 5]]]) {
    let answer;
    const pending = setup(context, [() => new Promise((resolve) => { answer = resolve; })]);
    await flush();
    if (closing) pending.finish(); else pending.leave();
    answer(answerOf(2026, 5));
    await flush();
    const next = setup(context, [() => new Promise(() => {})]);
    assert.deepEqual(next.shown(), kept);
    next.finish();
  }
});

test("关掉以后、离开以后,都不再问健康状态,进度事件来了也不理", async (context) => {
  for (const leaving of ["close", "leave"]) {
    const view = setup(context, [answerOf(2026, 5)], { healths: [healthOf({}, { progress: ["codex", 1, 9, 1] })] });
    await flush();
    assert.equal(view.shown()[0], "waiting");
    if (leaving === "close") view.banner.close();
    else view.leave();
    if (leaving === "leave") context.mock.timers.enable({ apis: ["setTimeout"] });
    const checks = view.checks();
    emit("codex", 2, 9);
    await view.wait(60);
    assert.equal(view.checks(), checks, leaving);
    if (leaving === "close") {
      assert.deepEqual(view.shown(), ["", 0]);
      view.leave();
    } else context.mock.timers.reset();
  }
});

test("问到一半就离开:答复回来以后也不再接着问", async (context) => {
  let answer;
  const view = setup(context, [answerOf(2026, 5)], { healths: [() => new Promise((resolve) => { answer = resolve; })] });
  await flush();
  view.leave();
  context.mock.timers.enable({ apis: ["setTimeout"] });
  answer(healthOf({}, { scanning: true }));
  await view.wait(60);
  assert.equal(view.checks(), 1);
  context.mock.timers.reset();
});

test("应用一直开着,过了一月就不再出现,不拿年底读到的充数", async (context) => {
  const december = setup(context, [answerOf(2026, 5)]);
  await flush();
  december.leave();
  const february = setup(context, [answerOf(2026, 5)], { now: new Date(2027, 1, 1) });
  await flush();
  assert.deepEqual([february.shown(), february.asked], [["", 0], []]);
  february.leave();
  const nextYear = setup(context, [() => { throw new Error("超时"); }], { now: new Date(2027, 11, 1) });
  await flush();
  assert.deepEqual(nextYear.shown(), ["", 0], "明年年底读不出来时,也不拿今年的顶上");
  nextYear.finish();
});

test("先发出、后读完的旧结果不盖掉新的;离开页面之前发出的也一样", async (context) => {
  const waiting = [];
  const later = () => new Promise((resolve) => { waiting.push(resolve); });
  const first = setup(context, [later]);
  await flush();
  first.leave();
  const second = setup(context, [later]);
  await flush();
  assert.equal(waiting.length, 2);
  waiting[1](answerOf(2026, 30));
  await flush();
  waiting[0](answerOf(2026, 10));
  await flush();
  assert.deepEqual(second.shown(), ["ready", 30]);
  second.leave();
  const third = setup(context, [later]);
  assert.deepEqual(third.shown(), ["ready", 30], "留给下一次的也是新的");
  third.finish();
});

test("用量记录删掉以后,横幅跟着收起,不再拿上次的数字充数", async (context) => {
  const first = setup(context, [answerOf(2026, 5)]);
  await flush();
  first.leave();
  const after = setup(context, [answerOf(2026, 0)]);
  await flush();
  assert.deepEqual(after.shown(), ["", 0]);
  after.finish();
});
