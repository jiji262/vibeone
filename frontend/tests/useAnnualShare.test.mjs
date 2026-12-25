import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

const { nextTick, ref } = await import("vue");
const { createShareStore, useAnnualShare } = await import("../src/composables/useAnnualShare.js");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { installCommand, problemText } = await import("../src/state/annualShare.js");

const NONE = { state: "", url: "", reach: "", expiresAt: "", problem: "" };
const STARTING = { ...NONE, state: "starting" };
const OPEN = { ...NONE, state: "open", url: "https://a-b.trycloudflare.com/xyz", expiresAt: "2026-12-26T01:20:00Z" };
const flush = async () => { for (let turn = 0; turn < 20; turn += 1) await Promise.resolve(); };

// 假的 Go 侧:now 是现在的状态,share、stop 改它;每次调用都记下来。visit 是进一次这个页面,同一个 store 可以进好几次。
function setup(context, { now = NONE, overrides = {} } = {}) {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const backend = { now, calls: [], images: [] };
  const api = {
    annualShare: async () => { backend.calls.push("status"); return backend.now; },
    shareAnnualReport: async (request) => { backend.calls.push("share"); backend.images.push(request); backend.now = backend.now.state ? backend.now : STARTING; return backend.now; },
    stopAnnualShare: async () => { backend.calls.push("stop"); backend.now = NONE; return NONE; },
    ...overrides,
  };
  const look = ref("深色");
  const store = createShareStore(api);
  const visit = () => {
    let share;
    const { unmount } = mount({ setup() { share = useAnnualShare(() => look.value, store); return () => null; } });
    return { share, unmount, publish: () => share.publish({ title: "2026 年度回顾", makeImage: async () => `图:${look.value}` }) };
  };
  const { share, unmount, publish } = visit();
  const wait = async (milliseconds) => { context.mock.timers.tick(milliseconds); await flush(); };
  const leave = () => { unmount(); context.mock.timers.reset(); };
  return { share, backend, look, wait, leave, publish, visit, unmount };
}

test("一进来先问有没有链接;没有就不再问,有就接着看", async (context) => {
  const none = setup(context);
  await flush();
  await none.wait(60_000);
  assert.deepEqual([none.share.status.value, none.backend.calls], [NONE, ["status"]]);
  none.leave();

  const kept = setup(context, { now: { ...OPEN, reach: "ok" } });
  await flush();
  assert.equal(kept.share.status.value.url, OPEN.url, "离开这一页再回来,链接还在");
  await kept.wait(5000);
  assert.deepEqual(kept.backend.calls, ["status", "status"]);
  kept.leave();
});

test("生成链接:按下之后才画图;没定下来时每秒问一次,定下来以后隔五秒", async (context) => {
  const { share, backend, wait, publish, leave } = setup(context);
  await flush();
  await publish();
  assert.deepEqual(backend.images, [{ title: "2026 年度回顾", image: "图:深色" }]);
  assert.deepEqual([share.status.value.state, share.busy.value], ["starting", false]);
  backend.now = OPEN;
  await wait(1000);
  assert.equal(share.status.value.url, OPEN.url);
  backend.now = { ...OPEN, reach: "ok" };
  await wait(1000);
  assert.equal(share.status.value.reach, "ok");
  const asked = backend.calls.length;
  await wait(4999);
  assert.equal(backend.calls.length, asked);
  await wait(1);
  assert.equal(backend.calls.length, asked + 1);

  backend.now = { ...NONE, problem: "broken" };
  await wait(5000);
  assert.equal(share.status.value.problem, "broken", "开着开着断了要看得到");
  const ended = backend.calls.length;
  await wait(60_000);
  assert.equal(backend.calls.length, ended, "没有链接了就不再问");
  leave();
});

test("停止之后才回来的旧状态不算数", async (context) => {
  let answer = () => {};
  let slow = false;
  const { share, backend, wait, leave } = setup(context, { overrides: {
    annualShare: () => (slow ? new Promise((resolve) => { answer = resolve; }) : Promise.resolve(OPEN)),
  } });
  await flush();
  assert.equal(share.status.value.url, OPEN.url);
  slow = true;
  await wait(1000);
  await share.stop();
  answer(OPEN);
  await flush();
  assert.deepEqual([share.status.value, backend.calls.at(-1)], [NONE, "stop"]);
  leave();
});

test("报告变了就提示链接里还是旧的,更新之后不再提示;换个页面回来也记得", async (context) => {
  const { share, backend, look, publish, unmount, visit, leave } = setup(context);
  await flush();
  await publish();
  assert.equal(share.outdated.value, false);
  look.value = "深色,不带费用";
  assert.equal(share.outdated.value, true, "关掉费用以后,链接里的图还带着费用");
  unmount();
  const again = visit();
  await flush();
  assert.equal(again.share.outdated.value, true);
  await again.publish();
  assert.deepEqual([again.share.outdated.value, backend.images.at(-1).image], [false, "图:深色,不带费用"]);
  await again.share.stop();
  look.value = "浅色";
  assert.equal(again.share.outdated.value, false, "没有链接就没有新旧之分");
  again.unmount();
  leave();
});

test("点了生成就离开,马上又回来:链接开好以后看得到、停得掉", async (context) => {
  let answer;
  const { backend, wait, publish, unmount, visit, leave } = setup(context, { overrides: {
    shareAnnualReport: () => new Promise((resolve) => { answer = () => { backend.now = STARTING; resolve(STARTING); }; }),
  } });
  await flush();
  void publish();
  await flush();
  unmount();
  const again = visit();
  await flush();
  assert.equal(again.share.busy.value, true, "还在生成,回来看到的也是正在生成");
  answer();
  await flush();
  assert.deepEqual([again.share.status.value.state, again.share.busy.value], ["starting", false]);
  backend.now = OPEN;
  await wait(1000);
  assert.equal(again.share.status.value.url, OPEN.url);
  await again.share.stop();
  assert.deepEqual([backend.calls.at(-1), again.share.status.value], ["stop", NONE]);
  again.unmount();
  leave();
});

test("画到一半离开了页面:当没点过,不上网也不弹失败", async (context) => {
  modalState.visible = false;
  const { share, backend, leave } = setup(context);
  await flush();
  await share.publish({ title: "回顾", makeImage: async () => "" });
  assert.deepEqual([backend.images, share.status.value, share.busy.value, modalState.visible], [[], NONE, false, false]);
  leave();
});

test("一进来没问到就接着问,已经开着的链接不会看不见", async (context) => {
  let broken = true;
  const { share, wait, leave } = setup(context, { overrides: {
    annualShare: async () => { if (broken) throw new Error("超时"); return { ...OPEN, reach: "ok" }; },
  } });
  await flush();
  assert.equal(share.status.value.state, "");
  broken = false;
  await wait(5000);
  assert.equal(share.status.value.url, OPEN.url);
  leave();
});

test("画图或请求出错时说明原因,按钮恢复,已有的链接照旧", async (context) => {
  const { share, backend, wait, leave } = setup(context, { now: { ...OPEN, reach: "ok" } });
  await flush();
  const failed = share.publish({ title: "回顾", makeImage: async () => { throw new Error("画布太大"); } });
  await flush();
  assert.equal(share.busy.value, true, "弹窗还没关,按钮先别放开");
  assert.deepEqual([String(modalState.title), modalState.content], ["没能生成链接", "画布太大"]);
  resolveModal(true);
  await failed;
  assert.deepEqual([share.busy.value, share.status.value.url, backend.images.length], [false, OPEN.url, 0]);
  const asked = backend.calls.length;
  await wait(5000);
  assert.equal(backend.calls.length, asked + 1, "失败以后照样盯着原来的链接");
  leave();
});

test("一时问不到状态就当没变,过一会儿再问;离开页面后不再问", async (context) => {
  let broken = false;
  let asked = 0;
  const { share, wait, leave } = setup(context, { overrides: {
    annualShare: async () => { asked += 1; if (broken) throw new Error("超时"); return { ...OPEN, reach: "ok" }; },
  } });
  await flush();
  broken = true;
  await wait(5000);
  assert.equal(share.status.value.url, OPEN.url);
  broken = false;
  await wait(5000);
  assert.equal(asked, 3);
  leave();
  context.mock.timers.enable({ apis: ["setTimeout"] });
  context.mock.timers.tick(60_000);
  await flush();
  await nextTick();
  assert.equal(asked, 3);
  context.mock.timers.reset();
});

test("问到一半就离开:答复回来以后也不再接着问", async (context) => {
  let answer;
  let asked = 0;
  const { leave } = setup(context, { overrides: { annualShare: () => { asked += 1; return new Promise((resolve) => { answer = resolve; }); } } });
  await flush();
  leave();
  context.mock.timers.enable({ apis: ["setTimeout"] });
  answer(OPEN);
  await flush();
  context.mock.timers.tick(60_000);
  await flush();
  assert.equal(asked, 1);
  context.mock.timers.reset();
});

// 原因码由 Go 侧给,少写一句说明,界面上就什么都不显示。
test("Go 侧的每一种原因都有说明", () => {
  const source = readFileSync(new URL("../../internal/sharelink/status.go", import.meta.url), "utf8");
  const codes = [...source.matchAll(/^\tProblem\w+\s+Problem = "([^"]*)"/gm)].map(([, code]) => code);
  assert.deepEqual(codes, ["", "missing", "limited", "unreachable", "broken", "expired"]);
  for (const code of codes) assert.equal(Boolean(problemText(code)), code !== "", code);
});

test("安装命令按系统给,Linux 只给下载页", () => {
  assert.equal(installCommand({ windows: true, platform: "Win32" }), "winget install --id Cloudflare.cloudflared");
  assert.equal(installCommand({ windows: false, platform: "MacIntel" }), "brew install cloudflared");
  assert.equal(installCommand({ windows: false, platform: "Linux x86_64" }), "");
});
