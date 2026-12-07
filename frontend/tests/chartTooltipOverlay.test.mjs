import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import "./wailsSetup.mjs";
import "./vueMount.mjs";

const { createRenderer, nextTick } = await import("vue");
const { default: TrendCard } = await import("../src/components/usage/local/TrendCard.vue");
const { default: HeatmapCard } = await import("../src/components/usage/local/HeatmapCard.vue");
const { default: UsageBarChart } = await import("../src/components/usage/UsageBarChart.vue");

const require = createRequire(import.meta.url);
const resolveConfig = require("tailwindcss/resolveConfig");
const tailwind = resolveConfig(require("../tailwind.config.cjs"));

function readSrc(relativePath) {
  return readFileSync(new URL(relativePath, import.meta.url), "utf8");
}

function zIndexOf(classes) {
  const match = classes.match(/(?:^|\s)z-(?:\[(\d+)\]|(\d+))(?=\s|$)/);
  assert.ok(match, `Missing stacking layer in ${classes}`);
  const value = match[1] ?? tailwind.theme.zIndex[match[2]];
  assert.ok(Number.isFinite(Number(value)), `Unresolved stacking layer in ${classes}`);
  return Number(value);
}

function createNode(tag, text = "") {
  return { tag, text, props: {}, children: [], parent: null, addEventListener() {}, removeEventListener() {} };
}

function detach(node) {
  if (!node.parent) return;
  const idx = node.parent.children.indexOf(node);
  if (idx >= 0) node.parent.children.splice(idx, 1);
  node.parent = null;
}

function textOf(node) {
  if (node.tag === "#text") return node.text;
  if (node.tag === "#comment") return "";
  return node.children.map(textOf).join("").replace(/\s+/g, " ");
}

function findAll(node, predicate, found = []) {
  if (predicate(node)) found.push(node);
  for (const child of node.children) findAll(child, predicate, found);
  return found;
}

function mountWithTeleport(component, props = {}) {
  const root = createNode("root");
  const teleportBody = createNode("body");
  const warnings = [];
  const insert = (child, parent, anchor) => {
    detach(child);
    const at = anchor ? parent.children.indexOf(anchor) : -1;
    if (at >= 0) parent.children.splice(at, 0, child);
    else parent.children.push(child);
    child.parent = parent;
  };
  const { createApp } = createRenderer({
    createElement: (tag) => createNode(tag),
    createText: (text) => createNode("#text", text),
    createComment: (text) => createNode("#comment", text),
    setText: (node, text) => { node.text = text; },
    setElementText: (node, text) => {
      node.children = text ? [{ ...createNode("#text", text), parent: node }] : [];
    },
    insert,
    insertStaticContent: (content, parent, anchor) => {
      const plain = String(content || "").replace(/<[^>]+>/g, " ").replace(/\s+/g, " ").trim();
      const node = createNode("static");
      if (plain) node.children = [{ ...createNode("#text", plain), parent: node }];
      insert(node, parent, anchor);
      return [node, node];
    },
    remove: detach,
    parentNode: (node) => node.parent,
    nextSibling: (node) => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
    patchProp: (node, key, _prev, next) => { node.props[key] = next; },
    querySelector: () => teleportBody,
  });
  const app = createApp(component, props);
  app.config.warnHandler = (message) => { warnings.push(message); };
  app.mount(root);
  return {
    root,
    teleportBody,
    unmount() {
      app.unmount();
      if (warnings.length) throw new Error(`Vue 警告：${warnings.join("\n")}`);
    },
  };
}

test("ChartTooltip 与 Tooltip 均以 fixed 策略 Teleport 到 body 且压过抽屉层级", () => {
  const chartTipSource = readSrc("../src/components/ui/ChartTooltip.vue");
  const tooltipSource = readSrc("../src/components/ui/Tooltip.vue");
  const drawerSource = readSrc("../src/components/ui/Drawer.vue");

  const drawerLayers = [...drawerSource.matchAll(/class="([^"]*\bz-(?:\d+|\[\d+\])[^"]*)"/g)];
  assert.equal(drawerLayers.length, 2);

  for (const [name, source] of [["ChartTooltip", chartTipSource], ["Tooltip", tooltipSource]]) {
    assert.match(source, /<Teleport to="body">/, `${name} 必须 Teleport 到 body 以免被 overflow-hidden 裁切`);
    assert.match(source, /strategy:\s*"fixed"/, `${name} 固定定位必须配 strategy: "fixed"`);
    assert.match(source, /flip\(/, `${name} 应启用 flip 自动翻转`);
    assert.match(source, /shift\(/, `${name} 应启用 shift 视口防溢出`);
    const layerClass = source.match(/class="([^"]*\bfixed\b[^"]*\bz-(?:\d+|\[\d+\])[^"]*)"/)?.[1];
    assert.ok(layerClass, `${name} 应带 fixed 与 z-index`);
    for (const [, classes] of drawerLayers) {
      assert.ok(zIndexOf(layerClass) > zIndexOf(classes), `${name} 层级应高于 Drawer`);
    }
  }
  assert.match(chartTipSource, /\bpointer-events-none\b/, "图表浮层不能拦截鼠标事件");
});

test("TrendCard 悬停柱子时浮层渲染在 body 传送门中，不被 overflow-hidden 卡片裁切", async (t) => {
  const { root, teleportBody, unmount } = mountWithTeleport(TrendCard, {
    timezone: "UTC",
    buckets: [
      {
        startAt: "2026-12-06T00:00:00Z",
        estimatedCostMicroUsd: 12_340_000,
        kpis: {
          activeSeconds: 39_540,
          tokenUsage: {
            inputNonCached: 120_000,
            outputNonReasoning: 4_790_459,
            inputCacheRead: 1_148_480_554,
          },
        },
      },
    ],
  });
  t.after(unmount);

  const bar = findAll(root, (node) => node.props?.role === "img")[0];
  assert.ok(bar, "应渲染趋势柱");
  assert.equal(findAll(teleportBody, (node) => node.props?.role === "tooltip").length, 0);

  bar.props.onMouseenter({ currentTarget: bar });
  await nextTick();

  const tipsInCard = findAll(root, (node) => node.props?.role === "tooltip");
  const tipsInBody = findAll(teleportBody, (node) => node.props?.role === "tooltip");
  assert.equal(tipsInCard.length, 0, "浮层不应留在 overflow-hidden 卡片内部");
  assert.equal(tipsInBody.length, 1, "浮层应通过 Teleport 渲染到 body");
  const bodyText = textOf(tipsInBody[0]);
  assert.match(bodyText, /12\/6/);
  assert.match(bodyText, /4,790,459/);
  assert.match(bodyText, /1,148,480,554/);

  bar.props.onMouseleave();
  await nextTick();
  assert.equal(findAll(teleportBody, (node) => node.props?.role === "tooltip").length, 0);
});

test("HeatmapCard 悬停热力格时浮层渲染在 body 传送门中并随移出收起", async (t) => {
  const { root, teleportBody, unmount } = mountWithTeleport(HeatmapCard, {
    timezone: "UTC",
    cells: [
      {
        startAt: "2026-12-06T09:00:00Z",
        hour: 9,
        kpis: { tokenUsage: { inputNonCached: 2500 } },
      },
    ],
  });
  t.after(unmount);

  const cellWrapper = findAll(root, (node) => typeof node.props?.onMouseenter === "function")[0];
  assert.ok(cellWrapper, "应渲染热力格");
  cellWrapper.props.onMouseenter({ currentTarget: cellWrapper });
  await nextTick();

  const tipsInCard = findAll(root, (node) => node.props?.role === "tooltip");
  const tipsInBody = findAll(teleportBody, (node) => node.props?.role === "tooltip");
  assert.equal(tipsInCard.length, 0);
  assert.equal(tipsInBody.length, 1);
  assert.match(textOf(tipsInBody[0]), /周日 00:00-01:00/);

  cellWrapper.props.onMouseleave();
  await nextTick();
  assert.equal(findAll(teleportBody, (node) => node.props?.role === "tooltip").length, 0);
});

test("UsageBarChart 悬停柱子时浮层渲染在 body 传送门中，避免被 UsagePanel 裁切", async (t) => {
  const { root, teleportBody, unmount } = mountWithTeleport(UsageBarChart, {
    days: [
      { date: "2026-12-06", turnsTotal: 12, cacheRead: 9000, input: 1000, output: 500, total: 10500 },
    ],
  });
  t.after(unmount);

  const bar = findAll(root, (node) => typeof node.props?.onMouseenter === "function")[0];
  assert.ok(bar, "应渲染每日构成柱");
  bar.props.onMouseenter({ currentTarget: bar });
  await nextTick();

  const tipsInCard = findAll(root, (node) => node.props?.role === "tooltip");
  const tipsInBody = findAll(teleportBody, (node) => node.props?.role === "tooltip");
  assert.equal(tipsInCard.length, 0);
  assert.equal(tipsInBody.length, 1);
  const tipText = textOf(tipsInBody[0]);
  assert.match(tipText, /2026-12-06/);
  assert.match(tipText, /12 轮/);

  bar.props.onMouseleave();
  await nextTick();
  assert.equal(findAll(teleportBody, (node) => node.props?.role === "tooltip").length, 0);
});

test("圆角卡片不使用粗彩边条、顶部彩色光晕或无效 Tailwind v3 .5 间距类", () => {
  const checkedFiles = [
    "../src/views/UsageLocal.vue",
    "../src/views/TakeoverClient.vue",
    "../src/views/Models.vue",
    "../src/views/Relay.vue",
    "../src/components/cursor/CursorStatCards.vue",
    "../src/components/cursor/RelayModeCard.vue",
    "../src/components/cursor/CursorCertificateCard.vue",
    "../src/components/usage/UsageKpiGrid.vue",
    "../src/components/clients/AliasTranslatorStrip.vue",
    "../src/components/clients/ClientSummaryBar.vue",
    "../src/components/clients/StepBlock.vue",
    "../src/components/clients/TakeoverControls.vue",
    "../src/components/providers/LocalAccountCard.vue",
  ];
  for (const file of checkedFiles) {
    const source = readSrc(file);
    assert.doesNotMatch(source, /\bborder-[tlrb]-\[[23]px\]/, `${file} 不应在圆角卡片上使用 3px 单边彩条`);
    assert.doesNotMatch(source, /inset-x-0 top-0 h-\[3px\]/, `${file} 不应在圆角卡片顶缘叠加彩条`);
    assert.doesNotMatch(source, /\b[pm][trblxy]?-(?:4|5|6|7|8|9)\.5\b/, `${file} 不应使用 Tailwind v3 不存在的 .5 间距类`);
  }

  const globalCSS = readSrc("../src/style/global.css");
  const heroBlock = globalCSS.slice(globalCSS.indexOf(".atr-surface-hero"), globalCSS.indexOf("/* 抽屉滑入"));
  assert.doesNotMatch(heroBlock, /radial-gradient\(/, "首屏与展示面不应叠彩色径向光晕");
});
