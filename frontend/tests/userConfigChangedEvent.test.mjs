import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { appState, startService } = await import("../src/state/appState.js");

// 绑定按方法 ID 调用;从生成的绑定源码里反查方法名,断言才读得懂。
const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/proxyservice.js", import.meta.url), "utf8");
const methodNames = new Map(
  [...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
    ([, name, id]) => [Number(id), name],
  ),
);

function providerNamed(displayName) {
  return {
    id: `prov-${displayName.toLowerCase()}`,
    displayName,
    type: "openai",
    baseURL: "https://api.example.com/v1",
    apiKey: "sk-test",
    models: [{ modelID: "gpt-test", displayName: "gpt-test", enabled: true }],
  };
}

// 用户在应用外手改后的 config.yaml:换了 Provider,路由也改成非默认值。
const handEditedConfig = { providers: [providerNamed("HandEdited")], routing: { mode: "upstream" } };

// 记录绑定调用与写盘载荷;responses 按方法名给返回值。
function recordBindingCalls(responses) {
  const calls = [];
  const saved = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) {
        return {};
      }
      const name = methodNames.get(args?.methodID) ?? String(args?.methodID);
      calls.push(name);
      if (name === "SaveUserConfig") {
        saved.push(args.args[0]);
      }
      return structuredClone(responses[name] ?? {});
    },
  });
  return { calls, saved };
}

// 界面停在手改之前的旧镜像。
function setStaleMirror() {
  appState.configHealth = { degraded: false, error: "", backupPath: "", archivedPath: "" };
  appState.providers = [providerNamed("Stale")];
  appState.routingMode = "local";
}

function emitUserConfigChanged(data) {
  window._wails.dispatchWailsEvent({ name: "user-config:changed", data });
}

async function settle() {
  for (let round = 0; round < 3; round += 1) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

function providerNames(providers) {
  return providers.map((provider) => provider.displayName);
}

test("夹具前提:绑定方法名能从生成代码反查", () => {
  for (const name of ["LoadUserConfig", "SaveUserConfig", "StartProxy"]) {
    assert.ok([...methodNames.values()].includes(name), name);
  }
});

test("收到热重载广播后界面镜像换成手改后的配置,且不调用任何绑定(不写盘)", async () => {
  setStaleMirror();
  const { calls } = recordBindingCalls({});
  emitUserConfigChanged(structuredClone(handEditedConfig));
  await settle();
  assert.deepEqual(providerNames(appState.providers), ["HandEdited"]);
  assert.equal(appState.routingMode, "upstream");
  assert.deepEqual(calls, [], `收到广播不应调用绑定,实际 ${calls.join(",")}`);
});

test("广播不带配置时整份重载一次,只读不写", async () => {
  setStaleMirror();
  const { calls } = recordBindingCalls({ LoadUserConfig: handEditedConfig });
  emitUserConfigChanged(null);
  await settle();
  assert.deepEqual(providerNames(appState.providers), ["HandEdited"]);
  assert.deepEqual(calls, ["LoadUserConfig"]);
});

test("收到热重载广播后启动服务写回的是手改内容,不再用旧界面状态覆盖", async () => {
  setStaleMirror();
  const { saved } = recordBindingCalls({ LoadUserConfig: handEditedConfig });
  emitUserConfigChanged(structuredClone(handEditedConfig));
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.equal(saved.length, 1);
  assert.deepEqual(providerNames(saved[0].providers), ["HandEdited"]);
  assert.equal(saved[0].routing.mode, "upstream");
});
