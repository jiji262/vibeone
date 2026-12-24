import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { canHostUpdatePrompt } from "../src/state/updatePrompt.js";

const resolved = (path) => ({ path, matched: [{ path }] });

test("主窗口的任意页面都能弹更新结果(设置页点了检查更新要立刻看到结论)", () => {
  for (const path of ["/relay", "/settings", "/usage", "/models", "/guide", "/clients/codex"]) {
    assert.equal(canHostUpdatePrompt(resolved(path), false), true, path);
  }
});

test("旧版书签不会阻止主窗口显示手动更新结果", () => {
  assert.equal(canHostUpdatePrompt(resolved("/activate"), false), true);
});

test("路由还没解析完(启动瞬间的 START_LOCATION)不弹,避免闪一下又消失", () => {
  assert.equal(canHostUpdatePrompt({ path: "/", matched: [] }, false), false);
  assert.equal(canHostUpdatePrompt(undefined, false), false);
});

test("子窗口不弹,否则会和主窗口各弹一份", () => {
  assert.equal(canHostUpdatePrompt(resolved("/models"), true), false);
});

test("App.vue 用宿主判定挂载更新弹窗,子窗口判据复用 bootRoute,不再只认 /relay", () => {
  const appSource = readFileSync(new URL("../src/App.vue", import.meta.url), "utf8");
  assert.doesNotMatch(appSource, /route\.path === "\/relay"/);
  assert.match(appSource, /import \{ isSecondaryWindow \} from "@\/utils\/bootRoute";/);
  assert.match(appSource, /canHostUpdatePrompt\(route, isSecondaryWindow\)/);
});

// 子窗口判据靠启动 hash 前缀;Go 侧改了子窗口地址而 bootRoute 没跟上,更新弹窗就会在两个窗口各弹一份。
test("Go 侧每个子窗口的启动地址都能被 bootRoute 认成子窗口", () => {
  const windowSource = readFileSync(new URL("../../internal/bridge/window.go", import.meta.url), "utf8");
  const bootSource = readFileSync(new URL("../src/utils/bootRoute.js", import.meta.url), "utf8");
  const prefixes = [...bootSource.matchAll(/"(#\/[^"]+)"/g)].map(([, prefix]) => prefix);
  const urls = [...windowSource.matchAll(/URL:\s+(?:fmt\.Sprintf\()?"([^"]+)"/g)].map(([, url]) => url);
  assert.ok(urls.length >= 2, `应找到模型配置与编辑器两个子窗口,实际 ${urls.join(",")}`);
  for (const url of urls) {
    const hash = url.slice(url.indexOf("#"));
    assert.ok(prefixes.some((prefix) => hash.startsWith(prefix)), `bootRoute 认不出子窗口 ${url}`);
  }
});
