import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import {
  cursorCaBlocksRelay,
  relayBadgeStatus,
} from "../src/state/uiClients.js";

// 证书没装时后端会清掉 Grok Build 的代理设置(internal/client/lifecycle_start.go),
// Grok Build 直连官方 —— 这条判据是中继页两处「别说假话」的共同底座。
test("只有 untrusted 算「Grok Build 被挡在中继外」", () => {
  assert.equal(cursorCaBlocksRelay("untrusted"), true);
  assert.equal(cursorCaBlocksRelay("needs_attention"), false);
  assert.equal(cursorCaBlocksRelay("error"), false);
  assert.equal(cursorCaBlocksRelay("ok"), false);
  assert.equal(cursorCaBlocksRelay(undefined), false);
});

// 只用 Claude Code / Codex 的用户不装证书,徽标不能因此告警;
// 但 Grok Build 没接进来时也不能报「转发中」,只说服务在跑。
test("服务在跑但证书没装时徽标是「运行中」，不告警也不报「转发中」", () => {
  assert.deepEqual(relayBadgeStatus(true, "local", "untrusted"), { tone: "accent", text: "运行中" });
});

test("证书正常/有残留时仍是转发中", () => {
  assert.deepEqual(relayBadgeStatus(true, "local", "ok"), { tone: "accent", text: "转发中" });
  assert.deepEqual(relayBadgeStatus(true, "local", "needs_attention"), { tone: "accent", text: "转发中" });
});

test("服务在跑时旁路说「Grok Build 不经过中继」", () => {
  assert.deepEqual(relayBadgeStatus(true, "upstream", "ok"), { tone: "warn", text: "Grok Build 不经过中继" });
  assert.deepEqual(relayBadgeStatus(true, "upstream", "untrusted"), { tone: "warn", text: "Grok Build 不经过中继" });
});

// 服务停了,整条链路都不转发;这时先报「不经过中继」会让人以为只有 Grok Build 出了问题。
test("服务停止优先于旁路:一律「已停止」", () => {
  assert.deepEqual(relayBadgeStatus(false, "upstream", "ok"), { tone: "neutral", text: "已停止" });
  assert.deepEqual(relayBadgeStatus(false, "local", "untrusted"), { tone: "neutral", text: "已停止" });
  assert.deepEqual(relayBadgeStatus(false, "local", "ok"), { tone: "neutral", text: "已停止" });
});
