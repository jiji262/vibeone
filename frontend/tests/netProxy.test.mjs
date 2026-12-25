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

test("中继页与 Grok Build 页保留系统代理提示,并加了手动代理一档", () => {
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

// 出站代理的作用范围按 Go 代码核实:渠道、模型列表、搜索抓取、Grok Build 转发与账号、更新都用 netproxy 的 client;
// 价格表检查用 http.DefaultClient、OTel 转发克隆 http.DefaultTransport,启动时被 netproxy.InstallDefaultTransport 接管。
// 社区价格表拉取用 netproxy.NewHTTPClient(internal/usage/pricing/community_fetch.go)。
// 临时链接:VibeOne 自己打开一次看通不通,走 netproxy.ProxyForRequest(internal/sharelink/probe.go);隧道是 cloudflared 自己连的,管不到。
// Grok Build 直接放行的 CONNECT 走 goproxy 的 ConnectDial(只认启动时的 HTTPS_PROXY 环境变量),三种模式都管不到它。
const PROXY_SCOPE =
  "VibeOne 自己发出的请求：渠道请求（含本机 Codex 账号）、模型列表与测速、联网搜索与网页抓取、转发给 Grok Build 官方的请求、Grok Build 账号的请求、检查更新与检查价格表、拉取社区价格表、确认年度回顾的临时链接能不能打开，以及转发到你原来配置的 OTel 导出地址。选「手动」时经由你填写的代理，选「直连」时一律直连，环境变量与系统里的代理都不用。本机地址始终直连；Grok Build 未被本机接管、直接放行的连接，以及临时链接用的 cloudflared，不受这项设置影响。";

// 联网清单每一行在作用范围句里的对应说法;null 表示不是 VibeOne 的出站请求。
// 新增一行时必须在这里表态,免得清单多了出站目的地,代理说明却没跟上。
const PROXY_SCOPE_BY_ROW = {
  provider: ["渠道请求", "模型列表与测速"],
  search: ["联网搜索"],
  fetch: ["网页抓取"],
  cursor: ["转发给 Grok Build 官方的请求"],
  "cursor-account": ["Grok Build 账号的请求"],
  chatgpt: ["本机 Codex 账号"],
  github: ["检查更新", "检查价格表"],
  "project-links": null, // 交由系统浏览器打开，使用浏览器自己的网络设置
  "community-prices": ["拉取社区价格表"],
  "annual-share": ["确认年度回顾的临时链接能不能打开", "临时链接用的 cloudflared"], // 后一个写明不受影响
  otel: null, // Claude Code / Codex 发到本机 18082,不是出站
  "otel-forward": ["OTel 导出地址"],
};

// 联网清单是单一真源:设置页、指南与 README 用同一句写明作用范围,且不能写成「全部经由」。
test("出站代理的作用范围:设置页、指南联网清单、README 三处同一句", () => {
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [
    ["NetworkProxySection", source("src/components/settings/NetworkProxySection.vue")],
    ["NetworkList", source("src/components/guide/NetworkList.vue")],
    ["README", readme],
  ]) {
    assert.ok(text.includes(PROXY_SCOPE), `${name} 的代理作用范围与另外两处不一致`);
    assert.equal(/全部(请求)?(都)?经由/.test(text), false, `${name} 把作用范围写成了全部经由`);
  }
});

test("联网清单的每个出站目的地都写进了代理作用范围", () => {
  const rowKeys = [...source("src/components/guide/NetworkList.vue").matchAll(/^\s+key: "([^"]+)",$/gm)].map(([, key]) => key);
  assert.deepEqual(rowKeys, Object.keys(PROXY_SCOPE_BY_ROW), "联网清单的行变了,先决定它是否受出站代理设置影响");
  for (const [key, phrases] of Object.entries(PROXY_SCOPE_BY_ROW)) {
    for (const phrase of phrases ?? []) {
      assert.ok(PROXY_SCOPE.includes(phrase), `${key} 行没写进作用范围:${phrase}`);
    }
  }
});

// 拉取频率按 Go 代码核实:成功后 24 小时内不再拉(communityRefreshInterval);失败不记成功时间,
// 距上次尝试满 1 小时(communityRetryInterval)、定价维护 hook 每小时检查一次(pricingCheckInterval)就再拉,
// 所以失败期间最多每小时一次,不能只写「每天最多一次」。
const COMMUNITY_FETCH_FREQUENCY = "每天最多一次，失败后每小时最多重试一次";

test("社区价格表一行:README 与指南写同一个 host、频率与关闭方式", () => {
  const refresh = source("../internal/usage/pricing/community_refresh.go");
  assert.match(refresh, /communityRefreshInterval\s*=\s*24 \* time\.Hour/, "成功后的拉取间隔变了,改联网清单的频率");
  assert.match(refresh, /communityRetryInterval\s*=\s*time\.Hour/, "失败后的重试间隔变了,改联网清单的频率");
  const hook = source("../internal/app/usage_pricing_maintenance.go");
  assert.match(hook, /const pricingCheckInterval = time\.Hour/, "定价维护 hook 的检查周期变了,改联网清单的频率");
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  for (const [name, text] of [["README", readme], ["NetworkList", source("src/components/guide/NetworkList.vue")]]) {
    assert.ok(text.includes("raw.githubusercontent.com"), `${name} 缺社区价格表的 host`);
    assert.ok(text.includes(COMMUNITY_FETCH_FREQUENCY), `${name} 的拉取频率没写失败后的重试`);
    assert.ok(text.includes("关闭「自动更新社区价格」"), `${name} 缺社区价格表的关闭方式`);
  }
});
