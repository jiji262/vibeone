import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { readySettings } from "./usageSettingsFixture.mjs";
import { mountTest, textOf } from "./vueTestRenderer.mjs";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { messageState } = await import("../src/composables/useMessage.js");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { isUsageConverting, legacyDatabaseRemovable, legacyDatabaseText, legacyRemovalModal } = await import("../src/state/usageLegacyDatabase.js");
const { default: UsageSettingsSection } = await import("../src/components/settings/UsageSettingsSection.vue");

globalThis.window.setTimeout ??= (callback, delay) => {
  const timer = setTimeout(callback, delay);
  timer.unref?.();
  return timer;
};

const LEGACY_BYTES = 5_189_615_616;
const CONVERTING_REASON = "usage agent is unavailable: usage database is being converted";
const bindingSource = readFileSync(new URL("../bindings/cursor/internal/bridge/usageservice.js", import.meta.url), "utf8");
const methodNames = new Map(
  [...bindingSource.matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(([, name, id]) => [Number(id), name]),
);

function health(legacyDatabaseBytes, agent = { running: true, ipcConnected: true }) {
  return { generatedAt: new Date().toISOString(), agent, sources: [], gaps: [], storage: { legacyDatabaseBytes } };
}

const changedHealth = () => {
  const value = health(LEGACY_BYTES);
  value.storage.legacyDatabaseChanged = true;
  return value;
};

const convertingHealth = () => ({ ...health(0, { running: false, action: "converting", lastError: CONVERTING_REASON }), storage: {} });

const settle = async () => {
  for (let index = 0; index < 4; index += 1) await new Promise((resolve) => setTimeout(resolve, 0));
};

// handlers 的函数每次调用都重新取值,用来模拟后端状态在中途变化。
async function mountSection(handlers) {
  const calls = [];
  const responses = { GetUsageSettings: readySettings, GetUsageCommunityPriceNotice: () => "", ...handlers };
  setTransport({
    call: async (objectID, _method, _windowName, args) => {
      if (objectID !== objectNames.Call) return {};
      const name = methodNames.get(args?.methodID) ?? String(args?.methodID);
      calls.push(name);
      return structuredClone((await responses[name]?.()) ?? null);
    },
  });
  const { app, root } = mountTest(UsageSettingsSection, (instance) => {
    instance.config.warnHandler = () => {};
  });
  await settle();
  return { app, root, calls };
}

function findButton(root, text) {
  let found = null;
  const walk = (node) => {
    if (!found && typeof node.props?.onClick === "function" && textOf(node).trim() === text) found = node;
    node.children?.forEach(walk);
  };
  walk(root);
  return found;
}

test("转换状态只认后端给的状态码,不看报错文案", () => {
  assert.equal(isUsageConverting(convertingHealth()), true);
  assert.equal(isUsageConverting({ agent: { action: "reconnect", lastError: CONVERTING_REASON } }), false);
  for (const unknown of [null, undefined, {}, { agent: {} }]) assert.equal(isUsageConverting(unknown), false);
});

test("没有旧库或还没读到状态时不出现这一行", () => {
  for (const value of [null, {}, { storage: {} }, health(0)]) {
    assert.equal(legacyDatabaseText(value, false), "");
    assert.equal(legacyDatabaseRemovable(value), false);
  }
  assert.match(legacyDatabaseText(health(LEGACY_BYTES), false), /4\.8 GiB/);
  assert.equal(legacyDatabaseRemovable(health(LEGACY_BYTES)), true);
});

test("旧库在转换之后又被写过:不再说已核对一致,也不当成可以删的备份", () => {
  const mac = legacyDatabaseText(changedHealth(), false);
  assert.doesNotMatch(mac, /核对一致|备份/);
  assert.ok(mac.includes("4.8 GiB") && mac.includes("~/.vibeone/data/usage/usage.db"), "要给出占用和手工删除的位置");
  assert.ok(legacyDatabaseText(changedHealth(), true).includes("%USERPROFILE%\\.vibeone\\data\\usage\\usage.db"));
  assert.equal(legacyDatabaseRemovable(changedHealth()), false);
});

test("确认框写明删哪个文件、释放多少、不能恢复,以及只有旧库里才有的东西", () => {
  const mac = legacyRemovalModal(health(LEGACY_BYTES), false);
  const windows = legacyRemovalModal(health(LEGACY_BYTES), true);
  assert.ok(mac.content.includes("~/.vibeone/data/usage/usage.db"));
  assert.ok(windows.content.includes("%USERPROFILE%\\.vibeone\\data\\usage\\usage.db"));
  for (const fragment of ["4.8 GiB", "不能恢复", "原始编号", "时间线", "旧版本"]) assert.ok(mac.content.includes(fragment), `确认框缺「${fragment}」`);
  assert.equal(mac.danger, true);
});

test("设置页:确认之前不删旧库,删完重读状态并撤下这一行", async () => {
  let bytes = LEGACY_BYTES;
  const { app, root, calls } = await mountSection({
    GetUsageHealth: () => health(bytes),
    RemoveUsageLegacyDatabase: () => {
      const freedBytes = bytes;
      bytes = 0;
      return { freedBytes, changed: false };
    },
  });
  assert.match(textOf(root), /旧版用量库/);
  findButton(root, "删除旧库").props.onClick();
  await settle();
  assert.equal(modalState.visible, true);
  resolveModal(false);
  await settle();
  assert.equal(calls.includes("RemoveUsageLegacyDatabase"), false, "取消后不能删");

  findButton(root, "删除旧库").props.onClick();
  await settle();
  resolveModal(true);
  await settle();
  assert.ok(calls.lastIndexOf("GetUsageHealth") > calls.indexOf("RemoveUsageLegacyDatabase"), "删完要重读状态");
  assert.equal(findButton(root, "删除旧库"), null);
  app.unmount();
});

test("设置页:旧库后来又被写过时不给删除按钮;点下去才发现的,说明没有删并撤下按钮", async () => {
  const opened = await mountSection({ GetUsageHealth: changedHealth });
  assert.ok(textOf(opened.root).includes(legacyDatabaseText(changedHealth(), false)));
  assert.equal(findButton(opened.root, "删除旧库"), null);
  opened.app.unmount();

  let changed = false;
  const { app, root } = await mountSection({
    GetUsageHealth: () => (changed ? changedHealth() : health(LEGACY_BYTES)),
    RemoveUsageLegacyDatabase: () => {
      changed = true;
      return { freedBytes: 0, changed: true };
    },
  });
  findButton(root, "删除旧库").props.onClick();
  await settle();
  resolveModal(true);
  await settle();
  assert.equal(messageState.current.type, "error");
  assert.match(messageState.current.content, /没有删除/);
  assert.ok(textOf(root).includes(legacyDatabaseText(changedHealth(), false)));
  assert.equal(findButton(root, "删除旧库"), null);
  app.unmount();
});

test("设置页:转换期间显示进行中而不是报错,结束后自动读出设置", async (t) => {
  t.mock.timers.enable({ apis: ["setInterval"] });
  let converting = true;
  const { app, root, calls } = await mountSection({
    GetUsageHealth: () => (converting ? convertingHealth() : health(LEGACY_BYTES)),
    GetUsageSettings: () => {
      if (converting) throw new Error(CONVERTING_REASON);
      return readySettings();
    },
  });
  assert.match(textOf(root), /正在转换用量库/);
  assert.equal(textOf(root).includes(CONVERTING_REASON), false, "转换不是故障,不显示报错");
  assert.equal(findButton(root, "检查价格表").props.disabled, true, "点了必失败又不显示报错的按钮不能让人点");
  converting = false;
  t.mock.timers.tick(3000);
  await settle();
  assert.doesNotMatch(textOf(root), /正在转换用量库/);
  assert.equal(textOf(root).includes(CONVERTING_REASON), false);
  assert.ok(findButton(root, "删除旧库"));
  assert.equal(findButton(root, "检查价格表").props.disabled, false);
  const loads = calls.length;
  t.mock.timers.tick(30_000);
  await settle();
  assert.equal(calls.length, loads, "转换结束后不再轮询");
  app.unmount();
});
