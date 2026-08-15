import test from "node:test";
import assert from "node:assert/strict";
import {
  UI_CLIENT_CURSOR,
  UI_CLIENT_IDS,
  cursorStatusText,
  cursorStatusTone,
  isTakeoverClient,
  isUIClient,
} from "../src/state/uiClients.js";

test("界面清单把 Cursor 排在接管客户端之前", () => {
  assert.deepEqual(UI_CLIENT_IDS, ["cursor", "claude-code", "codex"]);
  assert.equal(UI_CLIENT_IDS[0], UI_CLIENT_CURSOR);
});

test("Cursor 不是接管客户端,但仍是界面上的客户端", () => {
  assert.equal(isTakeoverClient("cursor"), false);
  assert.equal(isTakeoverClient("claude-code"), true);
  assert.equal(isTakeoverClient("codex"), true);
  assert.equal(isUIClient("cursor"), true);
  assert.equal(isUIClient("grok"), false);
});

test("Cursor 三态与 clientStatusTone 同值域", () => {
  assert.equal(cursorStatusTone(false, "local"), "idle");
  assert.equal(cursorStatusTone(false, "upstream"), "idle");
  assert.equal(cursorStatusTone(true, "local"), "ok");
  assert.equal(cursorStatusTone(true, "upstream"), "warn");
});

test("Cursor 状态文案与色阶一一对应", () => {
  assert.equal(cursorStatusText(false, "local"), "服务未启动");
  assert.equal(cursorStatusText(true, "local"), "转发中");
  assert.equal(cursorStatusText(true, "upstream"), "已旁路");
});
