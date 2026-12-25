import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { findByText, mountTest, textOf } from "./vueTestRenderer.mjs";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { default: NetworkProxySection } = await import("../src/components/settings/NetworkProxySection.vue");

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
      return structuredClone((typeof response === "function" ? await response(...(args?.args ?? [])) : response) ?? {});
    },
  });
  return calls;
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

function findInput(node) {
  if (node.type === "input") return node;
  return node.children?.map(findInput).find(Boolean) ?? null;
}

// 分段控件的文字包在 span 里,向上找到带点击处理的按钮再点。
function click(root, text) {
  let node = findByText(root, text);
  while (node && typeof node.props?.onClick !== "function") node = node.parent;
  node.props.onClick();
}

async function mountSection(responses) {
  const calls = recordBindingCalls(responses);
  const { root } = mountTest(NetworkProxySection, (app) => {
    app.config.warnHandler = () => {};
  });
  await settle();
  return { root, calls };
}

test("默认跟随系统:不显示地址框,没有改动时不能保存", async () => {
  const { root, calls } = await mountSection({ GetNetworkProxySettings: { mode: "system" } });
  assert.deepEqual(calls.map((call) => call.name), ["GetNetworkProxySettings"]);
  assert.equal(findInput(root), null);
  assert.equal(findByText(root, "保存").props.disabled, true);
  assert.match(textOf(root), /选「直连」时一律直连[^]*直接放行的连接，以及临时链接用的 cloudflared，不受这项设置影响/);
});

test("选手动、填地址、保存:载荷带模式与地址,回填后端规整后的地址", async () => {
  const saved = { mode: "manual", url: "http://127.0.0.1:7890" };
  const { root, calls } = await mountSection({ GetNetworkProxySettings: { mode: "system" }, SetNetworkProxySettings: saved });
  click(root, "手动");
  await settle();
  findInput(root).props.onInput({ target: { value: "127.0.0.1:7890" } });
  await settle();
  click(root, "保存");
  await settle();

  const save = calls.find((call) => call.name === "SetNetworkProxySettings");
  assert.deepEqual(save.args, [{ mode: "manual", url: "127.0.0.1:7890" }]);
  assert.equal(findInput(root).props.value, "http://127.0.0.1:7890");
  assert.equal(findByText(root, "保存").props.disabled, true);
});

test("后端拒绝时显示原因,保留用户输入", async () => {
  const { root } = await mountSection({
    GetNetworkProxySettings: { mode: "manual", url: "http://10.0.0.9:7890" },
    SetNetworkProxySettings: () => {
      throw new Error("暂不支持带账号密码的代理地址");
    },
  });
  findInput(root).props.onInput({ target: { value: "http://10.0.0.9:7891" } });
  await settle();
  click(root, "保存");
  await settle();
  assert.match(textOf(root), /暂不支持带账号密码的代理地址/);
  assert.equal(findInput(root).props.value, "http://10.0.0.9:7891");
});

test("读取失败时整节禁用,不能在不知道当前设置时覆盖它", async () => {
  const { root, calls } = await mountSection({
    GetNetworkProxySettings: () => {
      throw new Error("读取失败");
    },
  });
  click(root, "直连");
  await settle();
  click(root, "保存");
  await settle();
  assert.equal(calls.some((call) => call.name === "SetNetworkProxySettings"), false);
  assert.equal(findByText(root, "保存").props.disabled, true);
});
