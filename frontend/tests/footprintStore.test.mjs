import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

const { RESIDUE_POLL_LIMIT, createFootprintStore } = await import("../src/state/footprintStore.js");

const FOOTPRINT = { clients: [], cursorProxy: "off", pending: false, dataDir: "/tmp/.vibeone" };

function fakeApi(overrides = {}) {
  const calls = [];
  const api = {
    getManagedFootprint: async () => { calls.push("footprint"); return FOOTPRINT; },
    getLaunchResidue: async () => { calls.push("residue"); return { state: "clean", footprint: FOOTPRINT }; },
    restoreAllManaged: async (opts) => { calls.push(["restore", opts]); return FOOTPRINT; },
    ...overrides,
  };
  return { api, calls };
}

const noSleep = async () => {};

test("全部还原成功:清单换成返回值,启动残留提示条随之关闭", async () => {
  const { api, calls } = fakeApi();
  const store = createFootprintStore(api, { sleep: noSleep });
  const result = await store.restoreAll({ disableBindings: true });
  assert.deepEqual(result, { ok: true, error: "" });
  assert.deepEqual(calls, [["restore", { disableBindings: true }]]);
  assert.deepEqual(store.state.footprint, FOOTPRINT);
  assert.equal(store.state.residueDismissed, true);
  assert.equal(store.state.busy, false);
});

// 后端汇总返回错误时不带清单:要重新读一次,界面才看得到哪些还没还原。
test("全部还原失败:返回错误并重读清单,提示条不关", async () => {
  const { api, calls } = fakeApi({ restoreAllManaged: async () => { throw new Error("还原 codex 失败"); } });
  const store = createFootprintStore(api, { sleep: noSleep });
  const result = await store.restoreAll({});
  assert.equal(result.ok, false);
  assert.ok(result.error.includes("还原 codex 失败"));
  assert.deepEqual(calls, ["footprint"]);
  assert.equal(store.state.residueDismissed, false);
  assert.equal(store.state.busy, false);
});

test("还原进行中再点不会重复调用", async () => {
  let release;
  const pending = new Promise((resolve) => { release = resolve; });
  const { api, calls } = fakeApi({ restoreAllManaged: async (opts) => { calls.push(["restore", opts]); await pending; return FOOTPRINT; } });
  const store = createFootprintStore(api, { sleep: noSleep });
  const first = store.restoreAll({});
  assert.equal(await store.restoreAll({}), null);
  release();
  await first;
  assert.equal(calls.length, 1);
});

// 后端在 ApplicationStarted 里才拍启动残留;界面先读到空串(未知)时按上限重试,不当成「没有残留」。
test("启动残留还没检测时有限次重试,拿到结果即停", async () => {
  let round = 0;
  const { api } = fakeApi({ getLaunchResidue: async () => { round += 1; return { state: round < 3 ? "" : "found" }; } });
  const store = createFootprintStore(api, { sleep: noSleep });
  const residue = await store.loadResidue();
  assert.equal(residue.state, "found");
  assert.equal(round, 3);
  await store.loadResidue();
  assert.equal(round, 3, "拿到结果后应直接用缓存");
});

test("启动残留一直未知时最多重试 RESIDUE_POLL_LIMIT 次", async () => {
  let round = 0;
  const { api } = fakeApi({ getLaunchResidue: async () => { round += 1; return { state: "" }; } });
  const store = createFootprintStore(api, { sleep: noSleep });
  const residue = await store.loadResidue();
  assert.equal(residue.state, "");
  assert.equal(round, RESIDUE_POLL_LIMIT);
});

test("读清单失败时记下错误,保留上一次的清单", async () => {
  let fail = false;
  const { api } = fakeApi({ getManagedFootprint: async () => { if (fail) throw new Error("读取失败"); return FOOTPRINT; } });
  const store = createFootprintStore(api, { sleep: noSleep });
  await store.refresh();
  fail = true;
  await store.refresh();
  assert.deepEqual(store.state.footprint, FOOTPRINT);
  assert.ok(store.state.error.includes("读取失败"));
  assert.equal(store.state.loading, false);
});
