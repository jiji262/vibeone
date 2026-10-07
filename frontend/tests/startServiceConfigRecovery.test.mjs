import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { appState, bootstrapAppState, startService, syncServiceState } = await import("../src/state/appState.js");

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

// 磁盘上修好的配置:1 个 Provider + 非默认路由,用来区分「完整重载后的配置」与「界面上的旧配置」。
const repairedConfig = { providers: [providerNamed("Repaired")], routing: { mode: "upstream" } };

// 记录绑定调用与写盘载荷;responses 按方法名给返回值,值为函数时调用它(可抛错模拟失败)。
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
      const response = responses[name];
      return structuredClone((typeof response === "function" ? await response() : response) ?? {});
    },
  });
  return { calls, saved };
}

// 界面停在降级期间沿用的默认配置:没有 Provider、路由为默认值。
function setDegradedDefaults() {
  appState.configHealth = { degraded: true, error: "解析失败", backupPath: "", archivedPath: "" };
  appState.providers = [];
  appState.routingMode = "local";
}

test("夹具前提:绑定方法名能从生成代码反查", () => {
  for (const name of ["LoadUserConfig", "SaveUserConfig", "GetState", "StartProxy"]) {
    assert.ok([...methodNames.values()].includes(name), name);
  }
});

test("降级解除后启动服务先完整重载修好的配置再保存,不把默认配置写回磁盘", async () => {
  setDegradedDefaults();
  // 恢复后的第一次重载卡住不返回:启动服务若不等它,就会拿界面上的默认配置写盘。
  let releaseReload;
  const reloadGate = new Promise((resolve) => {
    releaseReload = resolve;
  });
  let loads = 0;
  const { saved } = recordBindingCalls({
    LoadUserConfig: async () => {
      loads += 1;
      if (loads === 1) {
        await reloadGate;
      }
      return repairedConfig;
    },
    GetState: { configDegraded: false },
  });
  await syncServiceState();
  const starting = startService();
  await new Promise((resolve) => setImmediate(resolve));
  releaseReload();
  const result = await starting;
  assert.deepEqual(result, { ok: true, error: "" });
  assert.equal(saved.length, 1);
  assert.deepEqual(saved[0].providers.map((provider) => provider.displayName), ["Repaired"]);
  assert.equal(saved[0].routing.mode, "upstream", "应是完整重载(含路由),不是只重载模型");
});

test("降级解除后重载失败时启动服务不写盘;下次启动重试重载后再保存", async () => {
  setDegradedDefaults();
  const failing = recordBindingCalls({
    LoadUserConfig: () => {
      throw new Error("load failed");
    },
    GetState: { configDegraded: false },
  });
  await syncServiceState();
  const failed = await startService();
  assert.equal(failed.ok, false);
  assert.equal(failing.saved.length, 0, `重载失败不应写盘,实际调用 ${failing.calls.join(",")}`);
  assert.ok(!failing.calls.includes("StartProxy"), `重载失败不应启动,实际调用 ${failing.calls.join(",")}`);
  const retry = recordBindingCalls({ LoadUserConfig: repairedConfig, GetState: { configDegraded: false } });
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.deepEqual(retry.saved[0].providers.map((provider) => provider.displayName), ["Repaired"]);
});

test("从未降级时启动服务的调用序列与载荷不变(正常路径)", async () => {
  appState.configHealth = { degraded: false, error: "", backupPath: "", archivedPath: "" };
  appState.providers = [providerNamed("Edited")];
  appState.routingMode = "local";
  const { calls, saved } = recordBindingCalls({ LoadUserConfig: repairedConfig, GetState: { configDegraded: false } });
  await syncServiceState();
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.deepEqual(calls, ["GetState", "LoadUserConfig", "SaveUserConfig", "LoadUserConfig", "StartProxy"]);
  assert.deepEqual(saved[0].providers.map((provider) => provider.displayName), ["Edited"]);
  assert.equal(saved[0].routing.mode, "local");
});

test("启动期间配置刚被修好:先拿到降级态再加载配置,恢复后启动服务不写回默认配置", async () => {
  // 健康状态的初值等于「健康」;若启动时先加载配置、后同步状态,
  // 在两次调用之间修好的文件会被看成「一直健康」,恢复检测落空。
  appState.configHealth = { degraded: false, error: "", backupPath: "", archivedPath: "" };
  appState.providers = [];
  appState.routingMode = "local";
  let fixed = false;
  const { saved } = recordBindingCalls({
    GetState: () => ({ configDegraded: !fixed }),
    LoadUserConfig: () => {
      if (fixed) {
        return repairedConfig;
      }
      fixed = true; // 这次加载拿到的还是默认配置,紧接着用户把文件修好了
      return { providers: [], routing: { mode: "local" } };
    },
  });
  await bootstrapAppState();
  await syncServiceState(); // 下一次心跳:降级已解除
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.deepEqual(saved.at(-1).providers.map((provider) => provider.displayName), ["Repaired"]);
});
