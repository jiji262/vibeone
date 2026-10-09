import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync, readdirSync } from "node:fs";
import {
  COMMUNITY_AUTO_UPDATE_NOTE,
  COMMUNITY_MODELS_NOTE,
  communityModelRows,
  communityTableText,
  communityUpdateResultText,
  priceMismatchRows,
  rateSummary,
  unknownModelRows,
} from "../src/state/usagePricingView.js";
import { PRICE_CATALOG_NOTE } from "../src/state/usageSettingsView.js";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const PRICING_DIR = new URL("../../internal/usage/pricing/", import.meta.url);
const SHA = "0123456789abcdef".repeat(4);
const CHINESE_COMPARISON = /(?:===|!==|case)\s*["'`][^"'`\n]*[一-鿿]/;

// 从 Go 源码取事实,让文案与代码绑在一起(范式:onboardingCopy.test.mjs)。
function goPricingSource() {
  return readdirSync(PRICING_DIR)
    .filter((file) => file.endsWith(".go") && !file.endsWith("_test.go"))
    .map((file) => readFileSync(new URL(file, PRICING_DIR), "utf8"))
    .join("\n");
}

function goStringConstant(name) {
  return goPricingSource().match(new RegExp(`\\b${name}\\s*=\\s*"([^"]+)"`))?.[1] || "";
}

test("社区价格表状态:版本取 sha256 前 12 位,写条目数与上次成功时间", () => {
  const text = communityTableText({ sha256: SHA, fetchedAt: "2026-10-09T02:00:00Z", entries: 812 });
  assert.match(text, /^版本 0123456789ab · 812 个模型 · 上次成功更新 \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
});

test("没有 fetchedAt 即在用随应用附带的副本;读不到表时直说", () => {
  assert.equal(communityTableText({ sha256: SHA, entries: 640 }), "版本 0123456789ab · 640 个模型 · 尚未下载，使用随应用附带的副本");
  assert.equal(communityTableText(null), "还没有读到社区价格表");
  assert.equal(communityTableText({ sha256: "", entries: 3 }), "还没有读到社区价格表");
});

test("立即更新的结果:有变化说会在后台重算,没变化说已是最新", () => {
  assert.equal(communityUpdateResultText(null), "");
  assert.match(communityUpdateResultText({ updated: true, entries: 812 }), /已更新.*后台重算/);
  assert.equal(communityUpdateResultText({ updated: false }), "社区价格表已是最新");
});

test("未定价清单按调用次数从多到少;原因码与 Go 侧一致,意外代码原样带出", () => {
  assert.equal(goStringConstant("UnknownReasonNoPublicPrice"), "no_public_price");
  assert.equal(goStringConstant("UnknownReasonOther"), "other");
  const rows = unknownModelRows([
    { provider: "openai", model: "codex-auto-review", count: 2033, reason: "other" },
    { provider: "openai", model: "gpt-5.3-codex-spark", count: 5874, reason: "no_public_price" },
    { provider: "openai", model: "legacy-model", count: 7, reason: "future_reason" },
    { model: "future-model" },
    { provider: "openai", model: "" },
  ]);
  assert.deepEqual(rows.map((row) => [row.model, row.countText, row.reasonText]), [
    ["gpt-5.3-codex-spark", "5,874 次调用", "无公开 API 价格"],
    ["codex-auto-review", "2,033 次调用", "其他"],
    ["legacy-model", "7 次调用", "其他：future_reason"],
    ["future-model", "", ""],
  ]);
  assert.equal(new Set(rows.map((row) => row.key)).size, rows.length);
});

test("社区价清单写调用次数;同名模型出现两次 key 也不重复", () => {
  const rows = communityModelRows([
    { provider: "anthropic", model: "claude-sonnet-5-5", count: 1020 },
    { provider: "anthropic", model: "claude-sonnet-5-5", count: 3 },
  ]);
  assert.deepEqual(rows.map((row) => row.countText), ["1,020 次调用", "3 次调用"]);
  assert.equal(new Set(rows.map((row) => row.key)).size, 2);
});

test("不一致清单列出两边费率,缺的分量不写", () => {
  assert.equal(rateSummary({ input: "5", cacheRead: "0.5", cacheWrite: "6.25", cacheWrite5m: null, output: "30", tool: "10" }),
    "输入 $5 · 缓存读 $0.5 · 缓存写 $6.25 · 输出 $30");
  const [row] = priceMismatchRows([{
    provider: "openai", model: "gpt-5.6-sol",
    catalogRates: { input: "5", output: "30" },
    communityRates: { input: "4", cacheWrite1h: "8", output: "20" },
  }]);
  assert.equal(row.model, "gpt-5.6-sol");
  assert.equal(row.catalogText, "内置：输入 $5 · 输出 $30");
  assert.equal(row.communityText, "社区：输入 $4 · 1 小时缓存写 $8 · 输出 $20");
});

test("自动更新说明的域名与 Go 侧社区表地址一致,并写明频率与可关闭", () => {
  const url = goStringConstant("CommunityTableURL");
  assert.ok(url, "internal/usage/pricing 里找不到 CommunityTableURL");
  assert.ok(COMMUNITY_AUTO_UPDATE_NOTE.includes(new URL(url).host), "说明里的域名与实际下载地址不一致");
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /关闭后/);
  assert.match(COMMUNITY_MODELS_NOTE, /近似/);
});

// 拉取频率与联网清单同一说法:短语取自 netProxy.test.mjs,那里已按 Go 源码核对成功间隔、失败重试间隔与检查周期。
const COMMUNITY_FETCH_FREQUENCY = read("./netProxy.test.mjs").match(/const COMMUNITY_FETCH_FREQUENCY = "([^"]+)";/)?.[1];

test("自动更新说明的三条事实与 Go 侧拉取器一致:频率同联网清单、通用 UA、走出站代理", () => {
  const source = goPricingSource();
  assert.match(source, /communityRefreshInterval\s*=\s*24 \* time\.Hour/);
  assert.match(source, /communityUserAgent\s*=\s*"Go-http-client\/1\.1"/);
  assert.match(source, /netproxy\.NewHTTPClient\(/);
  assert.ok(COMMUNITY_FETCH_FREQUENCY, "netProxy.test.mjs 里找不到 COMMUNITY_FETCH_FREQUENCY");
  assert.ok(COMMUNITY_AUTO_UPDATE_NOTE.includes(COMMUNITY_FETCH_FREQUENCY), "设置页的拉取频率与联网清单不一致");
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /不带应用版本与设备信息/);
  assert.match(COMMUNITY_AUTO_UPDATE_NOTE, /遵循出站代理设置/);
});

test("价格表说明不再承诺「下次启动补齐」,写明社区价、修正重算与「检查价格表」后的重算", () => {
  assert.doesNotMatch(PRICE_CATALOG_NOTE, /下次启动补齐/);
  assert.match(PRICE_CATALOG_NOTE, /LiteLLM 社区价格表/);
  assert.match(PRICE_CATALOG_NOTE, /点「检查价格表」装上新表/);
  assert.match(PRICE_CATALOG_NOTE, /内置价格被修正/);
  assert.match(PRICE_CATALOG_NOTE, /其余已算出的费用不变/);
});

test("价格视图只按原因码分支,不拿中文文案做比较", () => {
  for (const path of ["../src/state/usagePricingView.js", "../src/state/usageSettingsView.js"]) {
    assert.doesNotMatch(read(path), CHINESE_COMPARISON, path);
  }
});
