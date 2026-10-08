import { reportFrontendError } from "@/services/clientApi";

// 与 Go 侧 internal/bridge/frontend_error.go 同一套节流:同一内容 60 秒只报一次,全局每分钟最多 20 条。
// 前端先挡一道,刷屏时连 IPC 都不发;Go 侧还会再限长、脱敏、限频一次。
const REPORT_WINDOW_MS = 60_000;
const REPORT_BURST = 20;
const MESSAGE_LIMIT = 500;
const STACK_LIMIT = 2048;
const STACK_FRAMES = 20;
const FIELD_LIMIT = 200;
const ELLIPSIS = "…";
// UTF-16 高位代理区间:截断点落在代理对中间时退一位,不留半个字符。
const HIGH_SURROGATE_MIN = 0xd800;
const HIGH_SURROGATE_MAX = 0xdbff;
// 浏览器在 ResizeObserver 回调改布局时发的循环通知不是程序错误,不写日志。
const BENIGN_MESSAGE = /^ResizeObserver loop/;

export const ERROR_KINDS = Object.freeze({ VUE: "vue", WINDOW: "error", REJECTION: "unhandledrejection" });

function safeString(value) {
  if (value === undefined || value === null) {
    return "";
  }
  try {
    return String(value);
  } catch {
    return "[unprintable]";
  }
}

function truncate(text, limit) {
  if (text.length <= limit) {
    return text;
  }
  let cut = limit - ELLIPSIS.length;
  const lastCode = text.charCodeAt(cut - 1);
  if (lastCode >= HIGH_SURROGATE_MIN && lastCode <= HIGH_SURROGATE_MAX) {
    cut -= 1;
  }
  return text.slice(0, cut) + ELLIPSIS;
}

function describeError(error) {
  if (error === undefined || error === null) {
    return { message: String(error), stack: "" };
  }
  if (typeof error !== "object") {
    return { message: safeString(error), stack: "" };
  }
  const message = typeof error.message === "string" ? error.message : safeString(error);
  return { message, stack: typeof error.stack === "string" ? error.stack : "" };
}

function buildPayload({ kind, error, info, route } = {}) {
  const { message, stack } = describeError(error);
  return {
    kind: safeString(kind),
    message: truncate(message, MESSAGE_LIMIT),
    stack: truncate(stack.split("\n").slice(0, STACK_FRAMES).join("\n"), STACK_LIMIT),
    info: truncate(safeString(info), FIELD_LIMIT),
    route: truncate(safeString(route), FIELD_LIMIT),
  };
}

// 上报失败不重试:同步抛错与 reject 都在这里吞掉,否则会再触发一次 unhandledrejection 形成自激循环。
function dispatch(send, payload) {
  const pending = send(payload);
  if (pending && typeof pending.then === "function") {
    pending.then(undefined, () => {});
  }
}

// createErrorReporter 返回 report(input):去重、限频、防重入,任何异常都不外抛。返回是否真的发出。
export function createErrorReporter({ send, now = () => Date.now() }) {
  const seen = new Map();
  let accepted = [];
  let reporting = false;

  function admit(key, at) {
    for (const [seenKey, seenAt] of seen) {
      if (at - seenAt >= REPORT_WINDOW_MS) seen.delete(seenKey);
    }
    accepted = accepted.filter((acceptedAt) => at - acceptedAt < REPORT_WINDOW_MS);
    if (seen.has(key) || accepted.length >= REPORT_BURST) {
      return false;
    }
    seen.set(key, at);
    accepted.push(at);
    return true;
  }

  return function report(input) {
    if (reporting) {
      return false;
    }
    reporting = true;
    try {
      const payload = buildPayload(input);
      const key = [payload.kind, payload.message, payload.stack, payload.info, payload.route].join("\u0000");
      if (!admit(key, now())) {
        return false;
      }
      dispatch(send, payload);
      return true;
    } catch {
      return false;
    } finally {
      reporting = false;
    }
  };
}

export const reportError = createErrorReporter({ send: reportFrontendError });

// 监听器自身出错也不能外抛:window error 监听器里再抛,浏览器会再派发一次 error。
function guarded(listener) {
  return (event) => {
    try {
      listener(event);
    } catch {
      // 上报是尽力而为
    }
  };
}

// installErrorReporting 接住 Vue 渲染/生命周期错误、window 未捕获异常与未处理的 promise。不改写 console。
export function installErrorReporting(app, { currentPath = () => "", target = globalThis.window, report = reportError } = {}) {
  const route = () => {
    try {
      return safeString(currentPath());
    } catch {
      return "";
    }
  };
  app.config.errorHandler = (error, _instance, info) => {
    // 设置 errorHandler 后 Vue 不再自己打 console,这里照旧打一次,保留开发期可见性。
    console.error(error);
    report({ kind: ERROR_KINDS.VUE, error, info, route: route() });
  };
  target?.addEventListener?.("error", guarded((event) => {
    const message = event?.message;
    if (typeof message === "string" && BENIGN_MESSAGE.test(message)) return;
    report({ kind: ERROR_KINDS.WINDOW, error: event?.error ?? message, route: route() });
  }));
  target?.addEventListener?.("unhandledrejection", guarded((event) => {
    report({ kind: ERROR_KINDS.REJECTION, error: event?.reason, route: route() });
  }));
}
