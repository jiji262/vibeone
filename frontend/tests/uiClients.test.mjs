import test from "node:test";
import assert from "node:assert/strict";
import {
  UI_CLIENT_CURSOR,
  UI_CLIENT_IDS,
  cursorStatusText,
  cursorStatusTone,
  isTakeoverClient,
  isUIClient,
  takeoverPaused,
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
  assert.equal(cursorStatusText(true, "upstream"), "不经过中继");
});

// 只用 Claude Code / Codex 的用户从不装证书,激活后第一眼不该是黄色告警。
test("证书未安装是 idle 灰「未接入」，优先于旁路判定且不复用旁路文案", () => {
  assert.equal(cursorStatusTone(true, "local", "untrusted"), "idle");
  assert.equal(cursorStatusText(true, "local", "untrusted"), "未接入");
  // 用户没装证书时看到「不经过中继」会以为是自己关的
  assert.equal(cursorStatusTone(true, "upstream", "untrusted"), "idle");
  assert.notEqual(cursorStatusText(true, "upstream", "untrusted"), "不经过中继");
  assert.equal(cursorStatusText(true, "upstream", "untrusted"), "未接入");
});

test("服务未启动仍优先显示", () => {
  assert.equal(cursorStatusText(false, "local", "untrusted"), "服务未启动");
});

test("不支持的平台不报警", () => {
  assert.equal(cursorStatusTone(true, "local", "unsupported"), "ok");
  assert.equal(cursorStatusText(true, "local", "unsupported"), "转发中");
});

test("探测失败是 danger", () => {
  assert.equal(cursorStatusTone(true, "local", "error"), "danger");
  assert.equal(cursorStatusText(true, "local", "error"), "证书状态未知");
});

// warn 只留给「装过但有残留」:它需要用户处理,从没装过则不需要。
test("有残留证书时提示但不阻断", () => {
  assert.equal(cursorStatusTone(true, "local", "needs_attention"), "warn");
  assert.equal(cursorStatusText(true, "local", "needs_attention"), "检测到残留证书");
});

test("缺省参数保持旧行为", () => {
  assert.equal(cursorStatusTone(true, "local"), "ok");
  assert.equal(cursorStatusText(true, "upstream"), "不经过中继");
});

// 接管开关还开着,但服务停了:配置已按停止流程恢复,CLI 这时并不走本机中继。
test("接管开着但服务未运行 = 已暂停", () => {
  assert.equal(takeoverPaused({ enabled: true }, false), true);
  assert.equal(takeoverPaused({ enabled: true }, undefined), true);
  assert.equal(takeoverPaused({ enabled: true }, true), false);
  assert.equal(takeoverPaused({ enabled: false }, false), false);
  assert.equal(takeoverPaused(undefined, false), false);
  assert.equal(takeoverPaused(null, true), false);
});
