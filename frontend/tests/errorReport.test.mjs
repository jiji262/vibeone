import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 errorReport.js 的解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { createErrorReporter, installErrorReporting, reportError } = await import("../src/services/errorReport.js");

const WINDOW_MS = 60_000;

function recordingReporter() {
  const clock = { at: 1_000_000 };
  const sent = [];
  const report = createErrorReporter({ send: (payload) => sent.push(payload), now: () => clock.at });
  return { report, sent, clock };
}

// 等一轮宏任务,让 Node 有机会把未处理的 rejection 报出来。
function collectUnhandledRejections() {
  const reasons = [];
  const listener = (reason) => reasons.push(reason);
  process.on("unhandledRejection", listener);
  return {
    reasons,
    async settle() {
      await new Promise((resolve) => setTimeout(resolve, 20));
      process.off("unhandledRejection", listener);
    },
  };
}

test("上报载荷取 Error 的 message 与 stack,并截断长度与帧数", () => {
  const { report, sent } = recordingReporter();
  const error = new Error("x".repeat(2000));
  error.stack = Array.from({ length: 50 }, (_, index) => `at frame${index} (app.js:1:1)`).join("\n");
  assert.equal(report({ kind: "vue", error, info: "render function", route: "/models" }), true);
  const [payload] = sent;
  assert.equal(payload.kind, "vue");
  assert.equal(payload.info, "render function");
  assert.equal(payload.route, "/models");
  assert.ok(payload.message.length <= 500, `message 长度 ${payload.message.length}`);
  assert.equal(payload.stack.split("\n").length, 20);
});

test("截断不把 emoji 这类代理对切成半个字符", () => {
  const { report, sent } = recordingReporter();
  report({ kind: "vue", error: new Error(`${"a".repeat(498)}😀😀`) });
  const { message } = sent[0];
  assert.ok(message.length <= 500);
  assert.ok(message.endsWith("a…"), `截断点应退到代理对之前,实际结尾 ${JSON.stringify(message.slice(-3))}`);
});

test("非 Error 的抛出值也能上报,toString 抛错不会再抛出来", () => {
  const { report, sent } = recordingReporter();
  assert.equal(report({ kind: "unhandledrejection", error: "plain string" }), true);
  assert.equal(report({ kind: "unhandledrejection", error: undefined }), true);
  const hostile = { toString() { throw new Error("nope"); } };
  assert.doesNotThrow(() => report({ kind: "unhandledrejection", error: hostile }));
  assert.deepEqual(sent.slice(0, 2).map((payload) => payload.message), ["plain string", "undefined"]);
});

test("同一内容 60 秒内只上报一次,窗口过后再报", () => {
  const { report, sent, clock } = recordingReporter();
  const input = { kind: "vue", error: new Error("same"), route: "/relay" };
  report(input);
  clock.at += WINDOW_MS / 2;
  assert.equal(report(input), false);
  assert.equal(sent.length, 1);
  clock.at += WINDOW_MS;
  assert.equal(report(input), true);
  assert.equal(sent.length, 2);
});

test("每分钟最多上报 20 条,防止刷屏打满 IPC 与 app.log", () => {
  const { report, sent, clock } = recordingReporter();
  for (let index = 0; index < 25; index += 1) {
    report({ kind: "error", error: new Error(`distinct ${index}`) });
  }
  assert.equal(sent.length, 20);
  clock.at += WINDOW_MS;
  report({ kind: "error", error: new Error("after window") });
  assert.equal(sent.length, 21);
});

test("发送同步抛错:吞掉、不重试", () => {
  let calls = 0;
  const report = createErrorReporter({ send: () => { calls += 1; throw new Error("bridge missing"); } });
  assert.doesNotThrow(() => report({ kind: "vue", error: new Error("a") }));
  assert.equal(calls, 1);
});

test("发送 reject:不产生 unhandledrejection,也不重试", async () => {
  const rejections = collectUnhandledRejections();
  let calls = 0;
  const report = createErrorReporter({ send: () => { calls += 1; return Promise.reject(new Error("ipc down")); } });
  report({ kind: "vue", error: new Error("b") });
  await rejections.settle();
  assert.deepEqual(rejections.reasons, []);
  assert.equal(calls, 1);
});

test("上报过程中同步再触发上报(重入)被忽略,不形成自激循环", () => {
  let calls = 0;
  let report;
  report = createErrorReporter({
    send: (payload) => {
      calls += 1;
      report({ kind: "error", error: new Error(`nested ${payload.message}`) });
    },
  });
  report({ kind: "vue", error: new Error("outer") });
  assert.equal(calls, 1);
});

function fakeEventTarget() {
  const listeners = {};
  return {
    listeners,
    addEventListener(type, listener) {
      listeners[type] = listener;
    },
  };
}

test("安装后接住 Vue errorHandler、window error 与 unhandledrejection,并带当前路由", () => {
  const app = { config: {} };
  const target = fakeEventTarget();
  const reports = [];
  const originalConsoleError = console.error;
  const logged = [];
  console.error = (value) => logged.push(value);
  try {
    installErrorReporting(app, { currentPath: () => "/usage", target, report: (input) => reports.push(input) });
    const renderError = new Error("render boom");
    app.config.errorHandler(renderError, null, "render function");
    target.listeners.error({ error: new Error("script boom"), message: "script boom" });
    target.listeners.unhandledrejection({ reason: new Error("promise boom") });
    assert.deepEqual(logged, [renderError], "errorHandler 仍把错误打到 console,与 Vue 默认行为一致");
  } finally {
    console.error = originalConsoleError;
  }
  assert.deepEqual(reports.map(({ kind, route }) => [kind, route]), [
    ["vue", "/usage"],
    ["error", "/usage"],
    ["unhandledrejection", "/usage"],
  ]);
  assert.equal(reports[0].info, "render function");
});

test("ResizeObserver 循环通知不是错误,不上报;取路由抛错时路由记空", () => {
  const target = fakeEventTarget();
  const reports = [];
  installErrorReporting({ config: {} }, {
    currentPath: () => { throw new Error("router not ready"); },
    target,
    report: (input) => reports.push(input),
  });
  target.listeners.error({ error: null, message: "ResizeObserver loop completed with undelivered notifications." });
  target.listeners.error({ error: null, message: "Script error." });
  assert.deepEqual(reports.map(({ error, route }) => [error, route]), [["Script error.", ""]]);
});

// 绑定按方法 ID 调用;从生成的绑定源码里反查方法名。
const windowBindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/windowservice.js", import.meta.url), "utf8");
const reportMethodID = Number(windowBindingSource.match(/export function ReportFrontendError\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/)?.[1]);

test("默认上报经 WindowService.ReportFrontendError 绑定发出;桥接失败也不留 unhandledrejection", async () => {
  assert.ok(Number.isFinite(reportMethodID), "生成的绑定里应有 ReportFrontendError");
  const calls = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID === objectNames.Call) calls.push(args);
      throw new Error("transport down");
    },
  });
  const rejections = collectUnhandledRejections();
  try {
    assert.equal(reportError({ kind: "vue", error: new Error("via binding"), info: "setup function", route: "/guide" }), true);
    await rejections.settle();
  } finally {
    setTransport(null);
  }
  assert.deepEqual(rejections.reasons, []);
  assert.equal(calls.length, 1, "失败不重试");
  assert.equal(calls[0].methodID, reportMethodID);
  assert.deepEqual(
    { ...calls[0].args[0], stack: undefined },
    { kind: "vue", message: "via binding", stack: undefined, info: "setup function", route: "/guide" },
  );
});

test("main.js 在挂载前安装上报,只取路由路径;errorReport 不改写 console", () => {
  const mainSource = readFileSync(new URL("../src/main.js", import.meta.url), "utf8");
  const installAt = mainSource.indexOf("installErrorReporting(app, { currentPath: () => router.currentRoute.value.path })");
  assert.ok(installAt >= 0, "main.js 应以路由路径安装错误上报");
  assert.ok(installAt < mainSource.indexOf('app.mount("#root")'), "必须在首次渲染之前安装");
  const reportSource = readFileSync(new URL("../src/services/errorReport.js", import.meta.url), "utf8");
  assert.doesNotMatch(reportSource, /console\.\w+\s*=/);
});
