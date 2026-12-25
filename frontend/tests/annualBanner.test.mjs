import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

const { nextTick, ref } = await import("vue");
const { ANNUAL_BANNER_KEY, bannerYear, closeBanner } = await import("../src/state/annualBanner.js");
const { useAnnualBanner } = await import("../src/composables/useAnnualBanner.js");

const DECEMBER = new Date(2026, 11, 25, 12);
const memory = (initial = {}) => {
  const data = { ...initial };
  return { data, getItem: (key) => data[key] ?? null, setItem: (key, value) => { data[key] = value; } };
};
const blocked = { getItem() { throw new Error("SecurityError"); }, setItem() { throw new Error("QuotaExceededError"); } };
const settle = () => new Promise((resolve) => { setTimeout(resolve, 0); });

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

const reviewOf = (year, tokens) => ({ year, days: tokens ? [{ date: `${year}-05-01`, tokens, tone: 4 }] : [], totals: { tokens } });
const answerOf = (year, tokens) => ({ year, years: [year], review: reviewOf(year, tokens), cursorReadable: true });

// 挂上用着横幅的组件。answers 依次是每次读到的结果,函数表示自己决定。
function setup(answers, { now = DECEMBER, storage = memory() } = {}) {
  const asked = [];
  const scanning = ref(false);
  let banner;
  const read = async (year) => {
    asked.push(year);
    const answer = answers.length > 1 ? answers.shift() : answers[0];
    return typeof answer === "function" ? answer() : answer;
  };
  const { unmount } = mount({
    setup() {
      banner = useAnnualBanner(scanning, { read, clock: () => now, storage });
      return () => null;
    },
  });
  return { banner, asked, scanning, storage, unmount };
}
// 关掉横幅会清掉这次运行里记着的回顾,用例之间互不影响。
const finish = ({ banner, unmount }) => { banner.close(); unmount(); };

test("读到这一年的记录才出现;不在年底或已经关掉时一次都不读", async () => {
  const shown = setup([answerOf(2026, 5)]);
  assert.equal(shown.banner.review.value, null, "没读完之前不占地方");
  await settle();
  assert.equal(shown.banner.review.value.totals.tokens, 5);
  assert.deepEqual(shown.asked, [2026]);
  finish(shown);

  for (const options of [{ now: new Date(2026, 5, 1) }, { storage: memory({ [ANNUAL_BANNER_KEY]: "2026" }) }]) {
    const hidden = setup([answerOf(2026, 5)], options);
    await settle();
    hidden.scanning.value = true;
    await nextTick();
    hidden.scanning.value = false;
    await settle();
    assert.deepEqual([hidden.banner.review.value, hidden.asked], [null, []]);
    finish(hidden);
  }
});

test("这一年没有记录、读不出来时都不出现", async () => {
  for (const answer of [answerOf(2026, 0), () => { throw new Error("本机用量服务没有响应"); }]) {
    const hidden = setup([answer]);
    await settle();
    assert.equal(hidden.banner.review.value, null);
    finish(hidden);
  }
});

test("扫描收尾后重读一次;重读失败留着原来的数字", async () => {
  const live = setup([answerOf(2026, 5), answerOf(2026, 8), () => { throw new Error("超时"); }]);
  await settle();
  for (const [expected, asked] of [[8, 2], [8, 3]]) {
    live.scanning.value = true;
    await settle();
    assert.equal(live.asked.length, asked - 1, "扫描中不读");
    live.scanning.value = false;
    await settle();
    assert.deepEqual([live.banner.review.value.totals.tokens, live.asked.length], [expected, asked]);
  }
  finish(live);
});

test("离开再回来时先用上次读到的,不重放进场动画,也不等新的读完", async () => {
  const first = setup([answerOf(2026, 5)]);
  assert.equal(first.banner.entering.value, true);
  await settle();
  first.unmount();

  let answer;
  const again = setup([() => new Promise((resolve) => { answer = resolve; })]);
  assert.deepEqual([again.banner.review.value.totals.tokens, again.banner.entering.value], [5, false]);
  await settle();
  answer(answerOf(2026, 6));
  await settle();
  assert.equal(again.banner.review.value.totals.tokens, 6);
  finish(again);
});

test("还没读完就关掉,读完了也不再冒出来;还没读完就离开,结果留给下一次", async () => {
  for (const [leave, kept] of [[({ banner }) => banner.close(), null], [({ unmount }) => unmount(), 5]]) {
    let answer;
    const pending = setup([() => new Promise((resolve) => { answer = resolve; })]);
    leave(pending);
    answer(answerOf(2026, 5));
    await settle();
    const next = setup([() => new Promise(() => {})]);
    assert.equal(next.banner.review.value?.totals.tokens ?? null, kept);
    finish(next);
  }
});

test("应用一直开着,过了一月就不再出现,不拿年底读到的充数", async () => {
  const december = setup([answerOf(2026, 5)]);
  await settle();
  december.unmount();
  const february = setup([answerOf(2026, 5)], { now: new Date(2027, 1, 1) });
  await settle();
  assert.deepEqual([february.banner.review.value, february.asked], [null, []]);
  february.unmount();
  const nextYear = setup([() => { throw new Error("超时"); }], { now: new Date(2027, 11, 1) });
  await settle();
  assert.equal(nextYear.banner.review.value, null, "明年年底读不出来时,也不拿今年的顶上");
  finish(nextYear);
});

test("先发出、后读完的旧结果不盖掉新的;离开页面之前发出的也一样", async () => {
  const waiting = [];
  const later = () => new Promise((resolve) => { waiting.push(resolve); });
  const first = setup([later]);
  first.scanning.value = true;
  await nextTick();
  first.scanning.value = false;
  await nextTick();
  first.unmount();
  const second = setup([later]);
  assert.equal(waiting.length, 3);
  waiting[2](answerOf(2026, 30));
  await settle();
  waiting[1](answerOf(2026, 20));
  waiting[0](answerOf(2026, 10));
  await settle();
  assert.equal(second.banner.review.value.totals.tokens, 30);
  second.unmount();
  const third = setup([later]);
  assert.equal(third.banner.review.value.totals.tokens, 30, "留给下一次的也是新的");
  finish(third);
});

test("用量记录删掉以后,横幅跟着收起,不再拿上次的数字充数", async () => {
  const first = setup([answerOf(2026, 5)]);
  await settle();
  first.unmount();
  const after = setup([answerOf(2026, 0)]);
  await settle();
  assert.equal(after.banner.review.value, null);
  finish(after);
});
