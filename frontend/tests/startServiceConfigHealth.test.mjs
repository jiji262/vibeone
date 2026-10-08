import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

// 别名钩子必须先于 appState.js 的解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { appState, persistUserConfig, startService } = await import("../src/state/appState.js");

// 绑定按方法 ID 调用;从生成的绑定源码里反查方法名,断言才读得懂。
const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/proxyservice.js", import.meta.url), "utf8");
const methodNames = new Map(
  [...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
    ([, name, id]) => [Number(id), name],
  ),
);

// 记录经 Wails 运行时发出的绑定调用;一律返回 response(默认空对象),足以让启动流程走完。
function recordBindingCalls(response = {}) {
  const calls = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID === objectNames.Call) {
        calls.push(methodNames.get(args?.methodID) ?? String(args?.methodID));
      }
      return { ...response };
    },
  });
  return calls;
}

function setConfigHealth(degraded) {
  appState.configHealth = { degraded, error: degraded ? "解析失败" : "", backupPath: "", archivedPath: "" };
}

test("夹具前提:绑定方法名能从生成代码反查", () => {
  assert.ok([...methodNames.values()].includes("SaveUserConfig"));
  assert.ok([...methodNames.values()].includes("StartProxy"));
});

test("config.yaml 无法加载时启动服务不写盘,避免把原文件覆盖成内存里的默认配置", async () => {
  // 文件仍无法加载,后端下发的状态照旧是降级态。
  const calls = recordBindingCalls({ configDegraded: true, configError: "解析失败" });
  setConfigHealth(true);
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.deepEqual(calls, ["StartProxy"]);
});

test("配置正常时启动服务前照常保存界面上的配置", async () => {
  const calls = recordBindingCalls();
  setConfigHealth(false);
  const result = await startService();
  assert.deepEqual(result, { ok: true, error: "" });
  assert.ok(calls.includes("SaveUserConfig"), `应先保存配置,实际调用 ${calls.join(",")}`);
  assert.equal(calls.at(-1), "StartProxy");
});

test("config.yaml 无法加载时显式保存后立即刷新服务状态,横幅马上换成副本提示", async () => {
  const calls = recordBindingCalls();
  setConfigHealth(true);
  const result = await persistUserConfig();
  assert.equal(result.ok, true, result.error);
  const saveIndex = calls.indexOf("SaveUserConfig");
  assert.ok(saveIndex >= 0, `应写盘,实际调用 ${calls.join(",")}`);
  assert.ok(calls.indexOf("GetState", saveIndex) > saveIndex, `保存后应刷新服务状态,实际调用 ${calls.join(",")}`);
});

test("配置正常时显式保存不额外刷新服务状态(正常路径不变)", async () => {
  const calls = recordBindingCalls();
  setConfigHealth(false);
  const result = await persistUserConfig();
  assert.equal(result.ok, true, result.error);
  assert.ok(!calls.includes("GetState"), `不应额外调用 GetState,实际调用 ${calls.join(",")}`);
});
