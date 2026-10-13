import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import { mount, textOf, buttonsByText } from "./vueMount.mjs";

const { nextTick } = await import("vue");
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { appState } = await import("../src/state/appState.js");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { default: CursorCertificateCard } = await import("../src/components/cursor/CursorCertificateCard.vue");

const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/proxyservice.js", import.meta.url), "utf8");
const methodNames = new Map(
  [...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)]
    .map(([, name, id]) => [Number(id), name]),
);
const untrusted = { platform: "darwin", supported: true, trusted: false, state: "untrusted" };
const trusted = { ...untrusted, trusted: true, state: "ok", fingerprint: "CURRENT" };

function setup(t, responses) {
  appState.cursorCAStatus = { ...untrusted };
  const calls = [];
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methodNames.get(args.methodID);
      assert.ok(name, "binding method ID must resolve");
      calls.push(name);
      const response = responses[name];
      return structuredClone(typeof response === "function" ? await response() : response);
    },
  });
  const { root, unmount } = mount(CursorCertificateCard);
  t.after(() => { resolveModal(false); unmount(); });
  return { root, calls };
}

async function install(root) {
  const [button] = buttonsByText(root, "安装证书");
  assert.ok(button);
  const pending = button.props.onClick();
  assert.equal(modalState.title, "安装本机根证书");
  resolveModal(true);
  await new Promise((resolve) => setImmediate(resolve));
  await nextTick();
  return { pending };
}

test("安装后立即使用 API 返回的证书状态，不被旧查询结果覆盖", async (t) => {
  const { root, calls } = setup(t, { InstallCursorCA: trusted, GetCursorCAStatus: untrusted });
  const { pending } = await install(root);
  assert.match(textOf(root), /已安装/);
  assert.doesNotMatch(textOf(root), /未安装证书/);
  assert.equal(appState.cursorCAStatus.fingerprint, "CURRENT");
  assert.deepEqual(calls, ["InstallCursorCA"]);
  assert.equal(modalState.title, "证书已安装，还差最后一步");
  resolveModal(true);
  await pending;
});

test("安装调用成功但仍未检测到当前证书时，不显示成功弹窗", async (t) => {
  const { root } = setup(t, { InstallCursorCA: untrusted, GetCursorCAStatus: untrusted });
  const { pending } = await install(root);
  assert.equal(modalState.title, "安装证书失败");
  assert.match(modalState.content, /未检测到当前证书/);
  assert.match(textOf(root), /未安装证书/);
  resolveModal(true);
  await pending;
});

test("后端验证失败时刷新错误状态，显示真实原因而不是安装成功", async (t) => {
  const failed = { ...untrusted, probeFailed: true, state: "error", lastError: "keychain is locked" };
  const { root, calls } = setup(t, {
    InstallCursorCA: () => { throw new Error("keychain is locked"); },
    GetCursorCAStatus: failed,
  });
  const { pending } = await install(root);
  assert.equal(modalState.title, "安装证书失败");
  assert.match(modalState.content, /keychain is locked/);
  assert.match(textOf(root), /无法检测证书状态/);
  assert.deepEqual(calls, ["InstallCursorCA", "GetCursorCAStatus"]);
  resolveModal(true);
  await pending;
});

test("重新检测的通信错误不能被当作检测成功", async (t) => {
  const { root } = setup(t, { GetCursorCAStatus: () => { throw new Error("transport failed"); } });
  appState.cursorCAStatus = { ...untrusted, probeFailed: true, state: "error" };
  await nextTick();
  const [button] = buttonsByText(root, "重新检测");
  const pending = button.props.onClick();
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(modalState.title, "检测失败");
  assert.match(modalState.content, /transport failed/);
  resolveModal(true);
  await pending;
});