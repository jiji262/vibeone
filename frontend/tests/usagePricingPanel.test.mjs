import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./vueMount.mjs";
import { readFileSync } from "node:fs";

// 加载钩子必须先于组件解析注册,所以用动态 import。
const { createSSRApp, h } = await import("vue");
const { renderToString } = await import("vue/server-renderer");
const { default: UsagePricingPanel } = await import("../src/components/settings/UsagePricingPanel.vue");

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const render = (props) => renderToString(createSSRApp({ render: () => h(UsagePricingPanel, props) }));

test("没有社区表与清单时各自如实说明,不渲染空列表", async () => {
  const html = await render({ pricing: { unknownModels: [], communityModels: [], priceMismatches: [] }, ready: true });
  for (const fragment of ["还没有读到社区价格表", "目前没有未定价的模型", "目前没有按社区价估算的模型", "目前没有不一致的条目"]) {
    assert.ok(html.includes(fragment), `缺「${fragment}」`);
  }
  assert.equal(html.includes("<li"), false);
});

// 「还不知道」与「确实没有」要分开:设置没读到(加载中或加载失败)时不能说「目前没有…」。
test("设置还没读到时不渲染三张清单,不把未知说成没有", async () => {
  const empty = { unknownModels: [], communityModels: [], priceMismatches: [] };
  for (const props of [{ pricing: empty, ready: false }, { pricing: null, ready: true }, {}]) {
    const html = await render(props);
    for (const fragment of ["目前没有未定价的模型", "目前没有按社区价估算的模型", "目前没有不一致的条目", "未定价的模型", "<li"]) {
      assert.equal(html.includes(fragment), false, `${JSON.stringify(props)} 时不该出现「${fragment}」`);
    }
    assert.ok(html.includes("还没有读到社区价格表"));
  }
});

test("清单行写模型、次数与原因;不一致行写两边费率;更新结果显示在开关下方", async () => {
  const html = await render({
    ready: true,
    result: { updated: false },
    pricing: {
      communityTable: { sha256: "f".repeat(64), entries: 812 },
      unknownModels: [{ provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" }],
      communityModels: [{ provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 }],
      priceMismatches: [{
        provider: "openai", model: "gpt-5.6-sol",
        catalogRates: { input: "5", output: "30" }, communityRates: { input: "4", output: "20" },
      }],
    },
  });
  for (const fragment of ["ffffffffffff", "812 个模型", "尚未下载，使用随应用附带的副本", "gpt-5.3-codex-spark", "5,874 次调用",
    "无公开 API 价格", "claude-sonnet-5-5", "1,020 次调用", "内置：输入 $5 · 输出 $30", "社区：输入 $4 · 输出 $20", "社区价格表已是最新"]) {
    assert.ok(html.includes(fragment), `缺「${fragment}」`);
  }
  assert.equal((html.match(/<li/g) || []).length, 3);
});

test("开关与按钮的名字与联网披露一致:「自动更新社区价格」「立即更新」", () => {
  const source = read("../src/components/settings/UsagePricingPanel.vue");
  assert.match(source, /label="自动更新社区价格"/);
  assert.match(source, />立即更新<\/Button>/);
});

test("面板只用设计 token:无裸 hex、无任意圆角、无渐变、无 v-html,警示用 warn", () => {
  const source = read("../src/components/settings/UsagePricingPanel.vue");
  assert.doesNotMatch(source, /#[0-9a-fA-F]{3,8}\b/);
  assert.doesNotMatch(source, /rounded-\[/);
  assert.doesNotMatch(source, /gradient/);
  assert.doesNotMatch(source, /v-html/);
  assert.match(source, /text-warn-ink/);
});

// 「立即更新」是短词:catalog 按源串取 key,全仓只有一条译文。钉住它只属于价格面板,
// 将来别处的「立即更新」(例如应用更新)意思不同就要换源串(common-mistakes「同一个中文短词」)。
test("「立即更新」的 catalog 条目只属于价格面板,英文为 Update now", () => {
  const catalog = JSON.parse(read("../src/i18n/generated/catalog.json")).entries;
  const hits = Object.entries(catalog).filter(([, entry]) => entry.source === "立即更新");
  assert.equal(hits.length, 1, "catalog 里应有「立即更新」");
  const [[id, entry]] = hits;
  assert.deepEqual([...new Set(entry.refs.map((ref) => ref.file))], ["src/components/settings/UsagePricingPanel.vue"]);
  assert.equal(JSON.parse(read("../src/i18n/locales/en-US.json"))[id], "Update now");
});

// 内置社区价副本按 MIT 随应用分发,声明要随副本一起给到用户:面板底部可展开看原文。
// 声明是静态文本,与设置读没读到无关。
test("面板底部可展开查看内置社区价副本的 MIT 声明原文,设置没读到时也在", async () => {
  const notice = read("../../internal/usage/pricing/community/NOTICE");
  for (const props of [{ ready: true, pricing: { unknownModels: [], communityModels: [], priceMismatches: [] } }, {}]) {
    const html = await render({ ...props, notice });
    assert.match(html, /<details[\s>]/);
    for (const fragment of ["BerriAI/litellm", "MIT License", "Copyright (c) 2023 Berri AI", "Permission is hereby granted",
      "THE SOFTWARE IS PROVIDED"]) {
      assert.ok(html.includes(fragment), `缺「${fragment}」`);
    }
  }
  assert.doesNotMatch(await render({ ready: true }), /<details[\s>]/, "没拿到声明时不渲染空的展开块");
});
