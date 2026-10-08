import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于业务模块的解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const {
  NET_PROXY_MODE_DIRECT,
  NET_PROXY_MODE_MANUAL,
  NET_PROXY_MODE_SYSTEM,
  netProxyHint,
  networkProxySettingsChanged,
  normalizeNetworkProxySettings,
  shouldSuggestManualForPac,
} = await import("../src/state/netProxy.js");
const { getNetworkProxySettings, setNetworkProxySettings } = await import("../src/services/clientApi.js");

function source(path) {
  return readFileSync(new URL(`../${path}`, import.meta.url), "utf8");
}

// 绑定按方法 ID 调用;从生成的绑定源码里反查方法名。
const methodNames = new Map(
  [...source("bindings/cursor/internal/bridge/proxyservice.js").matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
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
      return structuredClone(responses[name] ?? {});
    },
  });
  return calls;
}

test("设置归一化:未知或缺省模式一律视为跟随系统,地址去首尾空白", () => {
  assert.deepEqual(normalizeNetworkProxySettings(undefined), { mode: NET_PROXY_MODE_SYSTEM, url: "" });
  assert.deepEqual(normalizeNetworkProxySettings({ mode: "pac", url: 7 }), { mode: NET_PROXY_MODE_SYSTEM, url: "" });
  assert.deepEqual(normalizeNetworkProxySettings({ mode: " Manual ", url: " 127.0.0.1:7890 " }), {
    mode: NET_PROXY_MODE_MANUAL,
    url: "127.0.0.1:7890",
  });
  assert.deepEqual(normalizeNetworkProxySettings({ mode: "direct" }), { mode: NET_PROXY_MODE_DIRECT, url: "" });
});

// 旧行为钉子:以前只在 netProxyUsingSystem 时显示「已识别系统代理」,环境变量与直连不显示。
test("代理提示:系统代理照旧,只在手动代理生效时多一档", () => {
  const cases = [
    [{ netProxySource: "system", netProxyActive: true, netProxyUsingSystem: true }, "system"],
    [{ netProxySource: "env", netProxyActive: true, netProxyUsingEnv: true }, ""],
    [{ netProxySource: "direct", netProxyActive: false }, ""],
    [{ netProxySource: "direct", netProxyActive: false, netProxyPacIgnored: true }, ""],
    [{}, ""],
    [{ netProxySource: "manual", netProxyActive: true }, "manual"],
    [{ netProxySource: "manual", netProxyActive: false }, ""],
  ];
  for (const [state, want] of cases) {
    assert.equal(netProxyHint(state), want, JSON.stringify(state));
  }
});

test("PAC 被忽略时只在跟随系统下建议改用手动", () => {
  assert.equal(shouldSuggestManualForPac(NET_PROXY_MODE_SYSTEM, { netProxyPacIgnored: true }), true);
  assert.equal(shouldSuggestManualForPac(NET_PROXY_MODE_MANUAL, { netProxyPacIgnored: true }), false);
  assert.equal(shouldSuggestManualForPac(NET_PROXY_MODE_SYSTEM, { netProxyPacIgnored: false }), false);
});

test("只有选路会变时才算有改动(跟随系统与直连下的地址不参与选路)", () => {
  const saved = { mode: NET_PROXY_MODE_SYSTEM, url: "" };
  assert.equal(networkProxySettingsChanged(saved, { mode: NET_PROXY_MODE_SYSTEM, url: "10.0.0.9:7890" }), false);
  assert.equal(networkProxySettingsChanged(saved, { mode: NET_PROXY_MODE_DIRECT, url: "" }), true);
  assert.equal(networkProxySettingsChanged(saved, { mode: NET_PROXY_MODE_MANUAL, url: "10.0.0.9:7890" }), true);
  const manual = { mode: NET_PROXY_MODE_MANUAL, url: "http://10.0.0.9:7890" };
  assert.equal(networkProxySettingsChanged(manual, { ...manual }), false);
  assert.equal(networkProxySettingsChanged(manual, { ...manual, url: "http://10.0.0.9:7891" }), true);
});

test("读写设置走 ProxyService 的两个新绑定,载荷原样带上模式与地址", async () => {
  const saved = { mode: "manual", url: "http://127.0.0.1:7890" };
  const calls = recordBindingCalls({ GetNetworkProxySettings: { mode: "system" }, SetNetworkProxySettings: saved });
  // 绑定把返回值包成生成的 NetworkProxySettings 类实例,比较字段即可。
  assert.deepEqual({ ...(await getNetworkProxySettings()) }, { mode: "system" });
  assert.deepEqual({ ...(await setNetworkProxySettings({ mode: "manual", url: "127.0.0.1:7890" })) }, saved);
  assert.deepEqual(calls.map((call) => call.name), ["GetNetworkProxySettings", "SetNetworkProxySettings"]);
  assert.deepEqual(calls[1].args, [{ mode: "manual", url: "127.0.0.1:7890" }]);
});

test("中继页与 Cursor 页保留系统代理提示,并加了手动代理一档", () => {
  for (const path of ["src/views/Relay.vue", "src/components/cursor/CursorAccessCard.vue"]) {
    const text = source(path);
    assert.match(text, /v-if="appState\.netProxyUsingSystem"[\s\S]*?已识别系统代理/, `${path} 的系统代理提示变了`);
    assert.match(text, /v-else-if="netProxyHint\(appState\) === 'manual'"[\s\S]*?已使用手动代理/, `${path} 缺手动代理提示`);
  }
});

test("设置页挂载「网络」小节,Settings.vue 只加 import 与一行挂载", () => {
  const text = source("src/views/Settings.vue");
  assert.ok(text.includes('import NetworkProxySection from "@/components/settings/NetworkProxySection.vue";'));
  assert.equal(text.match(/<NetworkProxySection\b/g)?.length, 1);
});

// 联网清单是单一真源:指南与 README 同步写明手动代理的作用范围,且不能写成「全部经由」。
test("联网清单在指南与 README 里同步说明手动代理与 Cursor 直通例外", () => {
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [["NetworkList", source("src/components/guide/NetworkList.vue")], ["README", readme]]) {
    assert.ok(text.includes("手动代理"), `${name} 没提手动代理`);
    assert.ok(text.includes("直接放行的连接不经过手动代理"), `${name} 没写 Cursor 直通例外`);
    assert.equal(/全部(请求)?(都)?经由/.test(text), false, `${name} 把作用范围写成了全部经由`);
  }
});
