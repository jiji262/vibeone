import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { findByText, mountTest, textOf } from "./vueTestRenderer.mjs";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { default: ConfigBackupSection } = await import("../src/components/settings/ConfigBackupSection.vue");

// 轻提示用 window.setTimeout 定时收起;测试环境补一个不挂住进程的实现。
globalThis.window.setTimeout ??= (callback, delay) => {
  const timer = setTimeout(callback, delay);
  timer.unref?.();
  return timer;
};

const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/proxyservice.js", import.meta.url), "utf8");
const methodNames = new Map(
  [...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
    ([, name, id]) => [Number(id), name],
  ),
);

// responses 的值为函数时调用它(可抛错模拟后端拒绝)。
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

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

function clickable(root, text) {
  let node = findByText(root, text);
  while (node && typeof node.props?.onClick !== "function") node = node.parent;
  return node;
}

async function mountSection(responses) {
  const calls = recordBindingCalls(responses);
  const { root } = mountTest(ConfigBackupSection, (app) => {
    app.config.warnHandler = () => {};
  });
  await settle();
  return { root, calls };
}

const POINTS = [
  { id: "1791000000000000000", createdAtUnixMs: 1791000000000, providerCount: 2, loadable: true },
  { id: "1790000000000000000", createdAtUnixMs: 1790000000000, providerCount: 0, loadable: false },
];

test("挂载时只读恢复点列表,能恢复的可点、读不了的禁用", async () => {
  const { root, calls } = await mountSection({ ListConfigRestorePoints: POINTS });
  assert.deepEqual(calls.map((call) => call.name), ["ListConfigRestorePoints"]);
  const text = textOf(root);
  assert.match(text, /2 个渠道/);
  assert.match(text, /无法读取/);
  const buttons = [];
  const walk = (node) => {
    if (typeof node.props?.onClick === "function" && textOf(node).trim() === "恢复") buttons.push(node);
    node.children?.forEach(walk);
  };
  walk(root);
  assert.equal(buttons.length, 2);
  assert.equal(Boolean(buttons[0].props.disabled), false);
  assert.equal(buttons[1].props.disabled, true);
});

test("没有恢复点时如实说明", async () => {
  const { root } = await mountSection({ ListConfigRestorePoints: [] });
  assert.match(textOf(root), /还没有恢复点/);
});

test("恢复先二次确认;确认后调用恢复、重读列表并刷新界面里的配置", async () => {
  const { root, calls } = await mountSection({ ListConfigRestorePoints: POINTS, RestoreConfigRestorePoint: null, LoadUserConfig: {} });
  clickable(root, "恢复").props.onClick();
  await settle();
  assert.equal(modalState.visible, true);
  assert.equal(calls.some((call) => call.name === "RestoreConfigRestorePoint"), false);
  resolveModal(true);
  await settle();
  await settle();
  const restore = calls.find((call) => call.name === "RestoreConfigRestorePoint");
  assert.deepEqual(restore.args, [POINTS[0].id]);
  assert.equal(calls.filter((call) => call.name === "ListConfigRestorePoints").length, 2);
  assert.ok(calls.some((call) => call.name === "LoadUserConfig"), "恢复后应整份刷新前端的配置镜像");
});

test("取消确认时不恢复", async () => {
  const { root, calls } = await mountSection({ ListConfigRestorePoints: POINTS });
  clickable(root, "恢复").props.onClick();
  await settle();
  resolveModal(false);
  await settle();
  assert.equal(calls.some((call) => call.name === "RestoreConfigRestorePoint"), false);
});

test("后端拒绝恢复时显示原因", async () => {
  const { root } = await mountSection({
    ListConfigRestorePoints: POINTS,
    RestoreConfigRestorePoint: () => {
      throw new Error("恢复后的配置与当前设置冲突,未做任何改动");
    },
  });
  clickable(root, "恢复").props.onClick();
  await settle();
  resolveModal(true);
  await settle();
  await settle();
  assert.match(textOf(root), /恢复后的配置与当前设置冲突/);
});

test("导出调用后端保存框;失败时显示原因", async () => {
  const { root, calls } = await mountSection({
    ListConfigRestorePoints: [],
    ExportConfig: () => {
      throw new Error("写入导出文件失败");
    },
  });
  clickable(root, "导出…").props.onClick();
  await settle();
  await settle();
  assert.deepEqual(calls.find((call) => call.name === "ExportConfig").args, []);
  assert.match(textOf(root), /写入导出文件失败/);
});

test("列表读取失败时显示原因,导出仍可用", async () => {
  const { root } = await mountSection({
    ListConfigRestorePoints: () => {
      throw new Error("读取恢复点目录失败");
    },
  });
  assert.match(textOf(root), /读取恢复点目录失败/);
  assert.equal(Boolean(clickable(root, "导出…").props.disabled), false);
});
