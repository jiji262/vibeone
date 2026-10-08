import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { mountTest, textOf } from "./vueTestRenderer.mjs";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { objectNames, setTransport } = await import("@wailsio/runtime");
const { modalState, resolveModal } = await import("../src/composables/useModal.js");
const { otelWriteNotes } = await import("../src/state/onboarding.js");
const { default: UsageSettingsSection } = await import("../src/components/settings/UsageSettingsSection.vue");

// 轻提示用 window.setTimeout 定时收起;测试环境补一个不挂住进程的实现。
globalThis.window.setTimeout ??= (callback, delay) => {
  const timer = setTimeout(callback, delay);
  timer.unref?.();
  return timer;
};

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const sectionSource = read("../src/components/settings/UsageSettingsSection.vue");
const viewSource = read("../src/state/usageSettingsView.js");
const methodNames = new Map(
  [...read("../bindings/cursor/internal/bridge/usageservice.js").matchAll(/export function (\w+)\([^)]*\) \{\s+return \$Call\.ByID\((\d+)/g)].map(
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

const settle = async () => {
  for (let index = 0; index < 4; index += 1) await new Promise((resolve) => setTimeout(resolve, 0));
};

function settings(overrides = {}) {
  return {
    sources: { claudeCode: { enabled: true, roots: [], autoRoots: ["/home/u/.claude/projects"] }, codex: { enabled: true, roots: [], autoRoots: [] } },
    otelEnabled: true, scanIntervalMinutes: 30, backfillDays: 90, updatedAt: "2026-10-08T00:00:00Z",
    pricing: { catalogVersion: "2026.10.1", effectiveAt: "2026-10-01T00:00:00Z", officialModels: [], currentPrices: [], modelAliases: {}, unknownModels: [] },
    ...overrides,
  };
}

const HEALTH = {
  generatedAt: "2026-10-08T01:00:00Z",
  sources: [{ sourceId: "claude-code", status: "complete", lastAttemptAt: "2026-10-08T00:30:00Z", lastSuccessAt: "2026-10-08T00:30:00Z" }],
  gaps: [],
};

function findSwitch(root, label) {
  let found = null;
  const walk = (node) => {
    if (node.props?.role === "switch" && node.props["aria-label"] === label) found = node;
    node.children?.forEach(walk);
  };
  walk(root);
  return found;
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

async function mountSection(responses) {
  const calls = recordBindingCalls({ GetUsageSettings: settings(), GetUsageHealth: HEALTH, ...responses });
  const { root } = mountTest(UsageSettingsSection, (app) => {
    app.config.warnHandler = () => {};
  });
  await settle();
  return { root, calls };
}

test("分区不接已退役的后台采集器开关,也不用 v-html", () => {
  for (const source of [sectionSource, viewSource]) {
    assert.equal(/setAgentEnabled|SetUsageAgentEnabled/.test(source), false, "不能把退役的 launchd agent 装回来");
    assert.equal(source.includes("v-html"), false);
  }
});

test("挂载时读设置与健康,显示开关、价格表版本与采集状态", async () => {
  const { root, calls } = await mountSection({});
  assert.deepEqual(calls.map((call) => call.name).sort(), ["GetUsageHealth", "GetUsageSettings"]);
  const text = textOf(root);
  assert.match(text, /2026\.10\.1/);
  assert.match(text, /已算出的费用不变/);
  assert.match(text, /上次成功/);
  for (const label of ["扫描 Claude Code 历史", "扫描 Codex 历史", "实时用量统计"]) {
    assert.equal(findSwitch(root, label)?.props["aria-checked"], true, `${label} 应显示为开启`);
  }
});

test("关闭 Codex 历史扫描只改这一个来源,其余设置原样回传", async () => {
  const { root, calls } = await mountSection({
    UpdateUsageSettings: (payload) => settings({ sources: { claudeCode: payload.sources.claudeCode, codex: payload.sources.codex } }),
  });
  findSwitch(root, "扫描 Codex 历史").props.onClick();
  await settle();
  const update = calls.find((call) => call.name === "UpdateUsageSettings");
  assert.deepEqual(update.args[0], {
    sources: { claudeCode: { enabled: true, roots: [] }, codex: { enabled: false, roots: [] } },
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90,
  });
  assert.equal(findSwitch(root, "扫描 Codex 历史").props["aria-checked"], false);
});

test("开启实时统计前先展示与改动清单同源的写入说明,取消就不写", async () => {
  const { root, calls } = await mountSection({ GetUsageSettings: settings({ otelEnabled: false }), SetUsageOTelEnabled: { enabled: true } });
  findSwitch(root, "实时用量统计").props.onClick();
  await settle();
  assert.equal(modalState.visible, true);
  for (const note of otelWriteNotes()) {
    assert.ok(modalState.content.includes(note.title), `确认框缺「${note.title}」`);
    assert.ok(modalState.content.includes(note.body), "确认框的写入说明与改动清单不同源");
  }
  resolveModal(false);
  await settle();
  assert.equal(calls.some((call) => call.name === "SetUsageOTelEnabled"), false);

  findSwitch(root, "实时用量统计").props.onClick();
  await settle();
  resolveModal(true);
  await settle();
  assert.deepEqual(calls.find((call) => call.name === "SetUsageOTelEnabled").args, [true]);
  assert.equal(findSwitch(root, "实时用量统计").props["aria-checked"], true);
});

test("关闭实时统计被拒时如实显示原因与「改回后重试」,开关保持开启", async () => {
  const reason = "restore Codex OTel table: usage token is still present";
  const { root, calls } = await mountSection({
    SetUsageOTelEnabled: () => {
      throw new Error(reason);
    },
  });
  findSwitch(root, "实时用量统计").props.onClick();
  await settle();
  assert.equal(modalState.visible, false, "关闭不需要确认");
  assert.deepEqual(calls.find((call) => call.name === "SetUsageOTelEnabled").args, [false]);
  const text = textOf(root);
  assert.ok(text.includes(reason), "没显示后端给出的原因");
  assert.match(text, /没有关闭/);
  assert.match(text, /改回后重试/);
  assert.equal(findSwitch(root, "实时用量统计").props["aria-checked"], true);
});

test("检查价格表只在点击时联网,之后重读设置并显示结果", async () => {
  const { root, calls } = await mountSection({ CheckUsagePriceCatalogUpdate: { updated: true, version: "2026.10.2" } });
  assert.equal(calls.some((call) => call.name === "CheckUsagePriceCatalogUpdate"), false);
  findButton(root, "检查价格表").props.onClick();
  await settle();
  const names = calls.map((call) => call.name);
  assert.ok(names.indexOf("CheckUsagePriceCatalogUpdate") >= 0);
  assert.ok(names.lastIndexOf("GetUsageSettings") > names.indexOf("CheckUsagePriceCatalogUpdate"), "检查后要重读设置");
  assert.match(textOf(root), /已更新到 2026\.10\.2/);
});

test("读不到用量设置时开关全部禁用并显示原因", async () => {
  const { root } = await mountSection({
    GetUsageSettings: () => {
      throw new Error("usage agent is unavailable");
    },
  });
  assert.match(textOf(root), /usage agent is unavailable/);
  for (const label of ["扫描 Claude Code 历史", "扫描 Codex 历史", "实时用量统计"]) {
    assert.equal(findSwitch(root, label).props.disabled, true, `${label} 应禁用`);
  }
});
