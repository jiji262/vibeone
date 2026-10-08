import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { mountTest, textOf } from "./vueTestRenderer.mjs";
import { h } from "vue";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { createUsageSettingsStore } = await import("../src/state/usageSettings.js");
const { exportRequest } = await import("../src/state/usageDashboard.js");
const { default: UsageExportButton } = await import("../src/components/usage/local/UsageExportButton.vue");

globalThis.window.setTimeout ??= (callback, delay) => {
  const timer = setTimeout(callback, delay);
  timer.unref?.();
  return timer;
};

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const methodNames = new Map(
  [...read("../bindings/cursor/internal/bridge/usageservice.js").matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
    ([, name, id]) => [Number(id), name],
  ),
);

function recordBindingCalls(responses) {
  const calls = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methodNames.get(args?.methodID) ?? String(args?.methodID);
      calls.push({ name, args: args?.args ?? [] });
      const response = responses[name];
      return structuredClone((typeof response === "function" ? await response(...(args?.args ?? [])) : response) ?? null);
    },
  });
  return calls;
}

const settle = async () => {
  for (let index = 0; index < 4; index += 1) await new Promise((resolve) => setTimeout(resolve, 0));
};

const ARTIFACT_ID = `sha256:${"c".repeat(64)}`;
// 自定义起止时间:相对范围(如 30d)按调用时刻展开,两次展开会差几毫秒。
const QUERY = {
  range: "custom", fromUTC: "2026-09-01T00:00:00.000Z", toUTC: "2026-10-01T00:00:00.000Z",
  timezone: "Asia/Shanghai", tools: ["codex"], models: [], projects: [], terminals: [],
};

function findButton(root) {
  let found = null;
  const walk = (node) => {
    if (!found && node.type === "button" && typeof node.props?.onClick === "function") found = node;
    node.children?.forEach(walk);
  };
  walk(root);
  return found;
}

async function clickExport(responses) {
  const calls = recordBindingCalls(responses);
  const { root } = mountTest({ render: () => h(UsageExportButton, { query: QUERY }) }, (app) => {
    app.config.warnHandler = () => {};
  });
  findButton(root).props.onClick();
  await settle();
  return { root, calls };
}

test("saveExport 先按筛选生成导出,再只把文件标识交给 Go 侧另存", async () => {
  const calls = [];
  const store = createUsageSettingsStore({
    exportData: async (request) => { calls.push(["export", request]); return { artifact: { id: ARTIFACT_ID } }; },
    saveExport: async (id) => { calls.push(["save", id]); return "/Users/u/Desktop/usage.csv"; },
  });
  assert.equal(await store.saveExport({ range: "7d" }, "csv"), "/Users/u/Desktop/usage.csv");
  assert.deepEqual(calls, [["export", { filter: { range: "7d" }, format: "csv" }], ["save", ARTIFACT_ID]]);
  assert.equal(store.saving, false);
});

test("saveExport:用户取消返回空串;生成失败或没有文件标识时返回 null 并记下原因", async () => {
  const cancelled = createUsageSettingsStore({ exportData: async () => ({ artifact: { id: ARTIFACT_ID } }), saveExport: async () => "" });
  assert.equal(await cancelled.saveExport({}, "csv"), "");
  assert.equal(cancelled.error, "");
  let saved = false;
  const missing = createUsageSettingsStore({ exportData: async () => ({}), saveExport: async () => { saved = true; return "/x"; } });
  assert.equal(await missing.saveExport({}, "csv"), null);
  assert.equal(saved, false);
  assert.ok(missing.error);
  const failed = createUsageSettingsStore({ exportData: async () => { throw new Error("context deadline exceeded"); } });
  assert.equal(await failed.saveExport({}, "csv"), null);
  assert.equal(failed.error, "context deadline exceeded");
});

test("「导出…」按当前筛选导出 CSV,再调用 SaveUsageExport(只传文件标识)", async () => {
  const { calls } = await clickExport({
    ExportUsage: { artifact: { id: ARTIFACT_ID, filename: "vibeone-usage.csv" } },
    SaveUsageExport: "/Users/u/Desktop/usage.csv",
  });
  assert.deepEqual(calls.map((call) => call.name), ["ExportUsage", "SaveUsageExport"]);
  assert.deepEqual(calls[0].args, [exportRequest(QUERY)]);
  assert.equal(calls[0].args[0].filter.fromUTC, QUERY.fromUTC, "导出范围要跟随当前筛选");
  assert.deepEqual(calls[0].args[0].filter.tools, ["codex"]);
  assert.deepEqual(calls[1].args, [ARTIFACT_ID]);
  assert.equal(modalState.visible, false);
});

test("导出失败(例如扫描中等锁超时)弹出原因与「稍后重试」,不去另存", async () => {
  const { root, calls } = await clickExport({
    ExportUsage: () => {
      throw new Error("context deadline exceeded");
    },
  });
  assert.equal(calls.some((call) => call.name === "SaveUsageExport"), false);
  assert.equal(modalState.visible, true);
  assert.ok(modalState.content.includes("context deadline exceeded"));
  assert.match(modalState.content, /稍后重试/);
  resolveModal(true);
  await settle();
  assert.equal(findButton(root).props.disabled, false, "失败后按钮要恢复可点");
});

test("用户在保存框里取消:不报错也不提示成功", async () => {
  const { root } = await clickExport({ ExportUsage: { artifact: { id: ARTIFACT_ID } }, SaveUsageExport: "" });
  assert.equal(modalState.visible, false);
  assert.match(textOf(root), /导出…/);
});

test("用量页头部挂载「导出…」并传入当前查询;按钮说明导出的是会话与请求明细", () => {
  const page = read("../src/views/UsageLocal.vue");
  assert.match(page, /<UsageExportButton :query="store\.query" \/>/);
  assert.match(read("../src/components/usage/local/UsageExportButton.vue"), /会话与请求明细/);
});
