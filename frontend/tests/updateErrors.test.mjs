import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册,所以用动态 import。
const { describeUpdateError } = await import("../src/state/updateErrors.js");
const { appState, updateViewState } = await import("../src/state/appState.js");

// errorCode 闭集只在 Go 侧定义(internal/updater/error_codes.go),这里直接读源码,两侧不会各写一份。
const goSource = readFileSync(new URL("../../internal/updater/error_codes.go", import.meta.url), "utf8");
const GO_CODES = [...goSource.matchAll(/^\s+code\w+\s+= "(\w+)"$/gm)].map(([, code]) => code);

function emit(name, data) {
  window._wails.dispatchWailsEvent({ name, data });
}

test("夹具前提:从 Go 源码读到完整闭集", () => {
  assert.equal(GO_CODES.length, 11, GO_CODES.join(","));
  assert.ok(GO_CODES.includes("manifest_not_found"));
});

test("闭集里每个 errorCode 都有可读原因,并附原始详情", () => {
  for (const code of GO_CODES) {
    const text = describeUpdateError({ code, error: "raw detail", appVersion: "1.0.0" });
    const [reason, blank, detail] = text.split("\n");
    assert.ok(reason && !reason.includes("raw detail"), `${code} 缺少可读原因: ${text}`);
    assert.equal(blank, "");
    assert.equal(detail, "详情：raw detail", code);
  }
});

test("404 写成找不到发布信息,不冒充已是最新", () => {
  const text = describeUpdateError({ code: "manifest_not_found", error: "update manifest request failed: 404 Not Found" });
  assert.equal(text, "找不到发布信息（仓库未公开或还没有发布）。\n\n详情：update manifest request failed: 404 Not Found");
  assert.doesNotMatch(text, /已是最新/);
});

test("上一轮安装失败按当前版本说明,没有原始详情时只给原因", () => {
  assert.equal(
    describeUpdateError({ code: "previous_install_failed", error: "", appVersion: "1.0.0" }),
    "上次更新未能完成，当前仍是 v1.0.0。安装日志见 logs/update.log。",
  );
});

test("没有 errorCode(旧载荷或认不出的失败)时照旧只显示原始串", () => {
  assert.equal(describeUpdateError({ code: "", error: "boom" }), "boom");
  assert.equal(describeUpdateError({ code: "unknown_future_code", error: "boom" }), "boom");
  assert.equal(describeUpdateError({ error: "" }), "");
});

test("事件带 errorCode 时弹窗显示原因+详情,随后的非错误事件清掉分类", () => {
  emit("update:error", {
    state: "error", error: "update manifest request failed: 404 Not Found",
    prompt: true, promptKind: "error", errorCode: "manifest_not_found",
  });
  assert.equal(appState.updatePromptVisible, true);
  assert.equal(
    String(updateViewState.promptContent),
    "找不到发布信息（仓库未公开或还没有发布）。\n\n详情：update manifest request failed: 404 Not Found",
  );
  emit("update:state", { state: "checking" });
  assert.equal(appState.updateErrorCode, "");
});

test("旧载荷没有 errorCode 时弹窗内容与旧版逐字一致", () => {
  emit("update:error", { state: "error", error: "download request failed: 500", prompt: true, promptKind: "error" });
  assert.equal(String(updateViewState.promptContent), "download request failed: 500");
  assert.equal(appState.updateErrorCode, "");
});

test("上一轮安装失败的回执事件按分类显示", () => {
  appState.appVersion = "1.0.0";
  emit("update:state", {
    state: "error", error: "boom", prompt: true, promptKind: "error", errorCode: "previous_install_failed",
    message: "上次更新未能完成（v1.0.0 → v1.1.0），当前仍是 v1.0.0。详情见 logs/update.log。",
  });
  assert.equal(
    String(updateViewState.promptContent),
    "上次更新未能完成，当前仍是 v1.0.0。安装日志见 logs/update.log。\n\n详情：boom",
  );
});
