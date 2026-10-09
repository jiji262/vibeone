import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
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
    otelEnabled: true, communityPriceAutoUpdate: true, scanIntervalMinutes: 30, backfillDays: 90, updatedAt: "2026-10-08T00:00:00Z",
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

// 许可声明用 Go 侧嵌进二进制的 NOTICE 原文,证明内置社区价副本的 MIT 声明能在界面上看到。
test("挂载时读设置、健康与社区价许可声明,显示开关、价格表版本、采集状态与声明", async () => {
  const { root, calls } = await mountSection({ GetUsageCommunityPriceNotice: read("../../internal/usage/pricing/community/NOTICE") });
  assert.deepEqual(calls.map((call) => call.name).sort(), ["GetUsageCommunityPriceNotice", "GetUsageHealth", "GetUsageSettings"]);
  const text = textOf(root);
  for (const pattern of [/2026\.10\.1/, /已算出的费用不变/, /上次成功/, /Copyright \(c\) 2023 Berri AI/]) assert.match(text, pattern);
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
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: true,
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

// 价格面板三张清单为空时的说法;设置没读到时一句都不能出现(未知不是「没有」)。
const EMPTY_LIST_SENTENCES = ["目前没有未定价的模型", "目前没有按社区价估算的模型", "目前没有不一致的条目"];

test("读不到用量设置时开关全部禁用并显示原因", async () => {
  const { root } = await mountSection({
    GetUsageSettings: () => {
      throw new Error("usage agent is unavailable");
    },
  });
  const text = textOf(root);
  assert.match(text, /usage agent is unavailable/);
  for (const label of ["扫描 Claude Code 历史", "扫描 Codex 历史", "实时用量统计", "自动更新社区价格"]) {
    assert.equal(findSwitch(root, label).props.disabled, true, `${label} 应禁用`);
  }
  assert.equal(findButton(root, "立即更新").props.disabled, true, "读不到设置时「立即更新」应禁用");
  for (const sentence of EMPTY_LIST_SENTENCES) {
    assert.equal(text.includes(sentence), false, `读不到设置时不该说「${sentence}」`);
  }
});

test("首次读取返回前不说「目前没有」,读到空清单后才说", async () => {
  let release;
  const pending = new Promise((resolve) => {
    release = resolve;
  });
  const { root } = await mountSection({ GetUsageSettings: () => pending });
  for (const sentence of EMPTY_LIST_SENTENCES) {
    assert.equal(textOf(root).includes(sentence), false, `读取返回前不该说「${sentence}」`);
  }
  release(settings());
  await settle();
  for (const sentence of EMPTY_LIST_SENTENCES) {
    assert.ok(textOf(root).includes(sentence), `读到空清单后应说「${sentence}」`);
  }
});

const COMMUNITY_PRICING = {
  communityTable: { sha256: "0123456789abcdef".repeat(4), fetchedAt: "2026-10-09T02:00:00Z", entries: 812, autoUpdate: true },
  unknownModels: [
    { provider: "openai", model: "codex-auto-review", count: 2033, reason: "other" },
    { provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" },
  ],
  communityModels: [{ provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 }],
  priceMismatches: [{
    provider: "openai", model: "gpt-5.6-sol",
    catalogRates: { input: "5", cacheRead: "0.5", cacheWrite: "6.25", output: "30" },
    communityRates: { input: "4", cacheRead: "0.4", cacheWrite: "5", output: "20" },
  }],
};
// 「立即更新」的三种对外失败文案,与 Go 侧 publicError 放行的哨兵错误逐字一致(下面的测试从 Go 源码核对)。
const COMMUNITY_FAILURES = ["无法连接社区价格表", "社区价格表未通过校验，已保留上次的副本", "社区价格表正在更新"];
const USAGE_GO_DIR = new URL("../../internal/usage/", import.meta.url);

function communitySettings(overrides = {}) {
  const base = settings();
  return { ...base, pricing: { ...base.pricing, ...COMMUNITY_PRICING }, ...overrides };
}

function usageGoSource() {
  return readdirSync(USAGE_GO_DIR, { recursive: true })
    .filter((file) => file.endsWith(".go") && !file.endsWith("_test.go"))
    .map((file) => readFileSync(new URL(file, USAGE_GO_DIR), "utf8"))
    .join("\n");
}

test("价格分区列出社区价格表状态与三张清单,挂载时不联网更新", async () => {
  const { root, calls } = await mountSection({ GetUsageSettings: communitySettings() });
  assert.equal(calls.some((call) => call.name === "UpdateUsageCommunityPrices"), false);
  const text = textOf(root);
  for (const fragment of ["0123456789ab", "812 个模型", "上次成功更新", "gpt-5.3-codex-spark", "5,874 次调用", "无公开 API 价格",
    "codex-auto-review", "其他", "claude-sonnet-5-5", "1,020 次调用", "内置：输入 $5", "社区：输入 $4"]) {
    assert.ok(text.includes(fragment), `缺「${fragment}」`);
  }
  assert.ok(text.indexOf("gpt-5.3-codex-spark") < text.indexOf("codex-auto-review"), "未定价清单按调用次数从多到少");
  assert.equal(findSwitch(root, "自动更新社区价格")?.props["aria-checked"], true);
});

test("关闭社区价自动更新只改这一项,其余设置原样回传", async () => {
  const { root, calls } = await mountSection({
    GetUsageSettings: communitySettings(),
    UpdateUsageSettings: (payload) => communitySettings({ communityPriceAutoUpdate: payload.communityPriceAutoUpdate }),
  });
  findSwitch(root, "自动更新社区价格").props.onClick();
  await settle();
  assert.deepEqual(calls.find((call) => call.name === "UpdateUsageSettings").args[0], {
    sources: { claudeCode: { enabled: true, roots: [] }, codex: { enabled: true, roots: [] } },
    modelAliases: {}, scanIntervalMinutes: 30, backfillDays: 90, communityPriceAutoUpdate: false,
  });
  assert.equal(findSwitch(root, "自动更新社区价格").props["aria-checked"], false);
});

test("立即更新只在点击时联网,之后重读设置并显示结果", async () => {
  const { root, calls } = await mountSection({
    GetUsageSettings: communitySettings(),
    UpdateUsageCommunityPrices: { checkedAt: "2026-10-09T03:00:00Z", updated: true, version: "litellm:0123456789ab", entries: 812 },
  });
  findButton(root, "立即更新").props.onClick();
  await settle();
  const names = calls.map((call) => call.name);
  assert.ok(names.indexOf("UpdateUsageCommunityPrices") >= 0);
  assert.ok(names.lastIndexOf("GetUsageSettings") > names.indexOf("UpdateUsageCommunityPrices"), "更新后要重读设置");
  assert.match(textOf(root), /社区价格表已更新/);
});

test("立即更新的三种失败文案与 Go 侧对外错误逐字一致", () => {
  const source = usageGoSource();
  for (const reason of COMMUNITY_FAILURES) {
    assert.ok(source.includes(`"${reason}"`), `internal/usage 里找不到「${reason}」`);
  }
});

test("立即更新失败时显示后端给出的对外原因,不重读设置", async () => {
  for (const reason of COMMUNITY_FAILURES) {
    const { root, calls } = await mountSection({
      GetUsageSettings: communitySettings(),
      UpdateUsageCommunityPrices: () => {
        throw new Error(reason);
      },
    });
    findButton(root, "立即更新").props.onClick();
    await settle();
    assert.ok(textOf(root).includes(reason), `没显示「${reason}」`);
    assert.equal(calls.filter((call) => call.name === "GetUsageSettings").length, 1);
  }
});
