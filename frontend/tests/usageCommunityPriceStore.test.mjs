import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { createUsageSettingsStore } from "../src/state/usageSettings.js";
import { readySettings } from "./usageSettingsFixture.mjs";

const HEALTH = { generatedAt: "2026-10-09T00:00:00Z", sources: [], gaps: [] };
const UPDATE_RESULT = { checkedAt: "2026-10-09T03:00:00Z", updated: true, version: "litellm:0123456789ab", entries: 812 };
// 与 Go 侧对外错误逐字一致(usageSettingsSection.test.mjs 从 Go 源码核对)。
const FAILURE = "无法连接社区价格表";

function fakeApi(overrides = {}) {
  const calls = [];
  const api = {
    settings: async () => { calls.push(["settings"]); return readySettings(); },
    health: async () => HEALTH,
    saveSettings: async (payload) => {
      calls.push(["saveSettings", payload]);
      return { ...readySettings(), communityPriceAutoUpdate: payload.communityPriceAutoUpdate };
    },
    updateCommunityPrices: async () => { calls.push(["updateCommunityPrices"]); return { ...UPDATE_RESULT }; },
    ...overrides,
  };
  return { api, calls };
}

async function loadedStore(overrides) {
  const { api, calls } = fakeApi(overrides);
  const store = createUsageSettingsStore(api);
  await store.load();
  return { store, calls };
}

const savedPayloads = (calls) => calls.filter(([name]) => name === "saveSettings").map(([, payload]) => payload);

test("写回设置总是带上社区价自动更新开关,后端没给时按开启处理", async () => {
  const { store, calls } = await loadedStore();
  await store.setSourceEnabled("codex", false);
  assert.equal(savedPayloads(calls)[0].communityPriceAutoUpdate, true);
});

test("关闭社区价自动更新只改这一项,其余设置原样回传", async () => {
  const { store, calls } = await loadedStore();
  await store.setCommunityAutoUpdate(false);
  assert.deepEqual(savedPayloads(calls)[0], {
    sources: { claudeCode: { enabled: true, roots: ["/history/claude"] }, codex: { enabled: true, roots: ["/history/codex"] } },
    modelAliases: { legacy: "claude-opus" }, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: false,
  });
  assert.equal(store.settings.communityPriceAutoUpdate, false);
  assert.equal(store.saving, false);
});

test("立即更新后重读设置并记下结果", async () => {
  const { store, calls } = await loadedStore();
  assert.deepEqual(await store.updateCommunityPrices(), UPDATE_RESULT);
  assert.deepEqual(calls.map(([name]) => name), ["settings", "updateCommunityPrices", "settings"]);
  assert.deepEqual(store.communityResult, UPDATE_RESULT);
  assert.equal(store.error, "");
  assert.equal(store.saving, false);
});

test("立即更新失败时如实显示后端给的原因,不重读设置也不记结果", async () => {
  const { store, calls } = await loadedStore({ updateCommunityPrices: async () => { throw new Error(FAILURE); } });
  assert.equal(await store.updateCommunityPrices(), null);
  assert.equal(store.error, FAILURE);
  assert.equal(calls.filter(([name]) => name === "settings").length, 1);
  assert.equal(store.communityResult, null);
});

test("更新成功但重读设置失败时说明仍显示旧数据", async () => {
  let reads = 0;
  const { store } = await loadedStore({
    settings: async () => {
      reads += 1;
      if (reads > 1) throw new Error("usage agent is unavailable");
      return readySettings();
    },
  });
  assert.equal(await store.updateCommunityPrices(), null);
  assert.match(store.error, /设置重载失败/);
  assert.equal(store.communityResult, null);
});

test("加载时一并读社区价许可声明;读不到只是不显示,不算设置错误", async () => {
  const notice = "MIT License\n\nCopyright (c) 2023 Berri AI\n";
  const { store } = await loadedStore({ communityPriceNotice: async () => notice });
  assert.equal(store.communityNotice, notice);
  for (const communityPriceNotice of [async () => { throw new Error("bindings unavailable"); }, async () => null]) {
    const failed = await loadedStore({ communityPriceNotice });
    assert.equal(failed.store.communityNotice, "");
    assert.equal(failed.store.error, "");
    assert.equal(failed.store.ready, true);
  }
});
