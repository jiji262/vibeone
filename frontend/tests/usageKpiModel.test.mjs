import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { kpiGroups } from "../src/components/usage/usageKpiModel.js";

const kpis = [
  { key: "estimated_cost_micro_usd", value: 11014420000, known: true, delta: 0.07 },
  { key: "tokens", value: 14300000000, known: true, delta: 0.282 },
  { key: "input_tokens", value: 525000000, known: true },
  { key: "output_tokens", value: 39100000, known: true },
  { key: "cache_tokens", value: 13800000000, known: true },
  { key: "active_seconds", value: 1993620, known: true, delta: 3.49 },
  { key: "total_seconds", value: 2834880, known: true },
  { key: "sessions", value: 713, known: true },
  { key: "total_messages", value: 184463, known: true },
  { key: "user_messages", value: 15760, known: true, delta: -0.188 },
  { key: "requests", value: 900, known: true },
  { key: "attempts", value: 950, known: true },
  { key: "errors", value: 4, known: true },
  { key: "retries", value: 6, known: true },
  { key: "p95_latency_millis", value: 450, known: true },
];

test("第一组固定 5 张：费用、总/输入/输出/缓存 Token", () => {
  const groups = kpiGroups(kpis);
  assert.deepEqual(groups.primary.map((c) => c.key),
    ["estimated_cost_micro_usd", "tokens", "input_tokens", "output_tokens", "cache_tokens"]);
  assert.equal(groups.primary[0].tone, "cost");
  assert.equal(groups.primary[0].delta, "+7.0%");
});

test("活动组固定 5 张，活跃时长走 time 色", () => {
  const groups = kpiGroups(kpis);
  assert.deepEqual(groups.activity.map((c) => c.key),
    ["active_seconds", "total_seconds", "sessions", "total_messages", "user_messages"]);
  assert.equal(groups.activity[0].tone, "time");
  assert.equal(groups.activity[4].delta, "-18.8%");
});

test("请求组固定 5 张", () => {
  const groups = kpiGroups(kpis);
  assert.deepEqual(groups.request.map((c) => c.key),
    ["requests", "attempts", "errors", "retries", "p95_latency_millis"]);
});

test("缺失指标降级成占位而不是消失", () => {
  const groups = kpiGroups([{ key: "tokens", value: 5, known: true }]);
  assert.equal(groups.primary.length, 5);
  assert.equal(groups.primary[0].value, "—");
  assert.equal(groups.primary[0].delta, "");
  assert.equal(groups.activity.length, 5);
});

test("known=false 的指标不显示数字", () => {
  const groups = kpiGroups([{ key: "estimated_cost_micro_usd", value: 123, known: false }]);
  assert.equal(groups.primary[0].value, "—");
});

test("每张卡都有中文标签", () => {
  for (const card of Object.values(kpiGroups(kpis)).flat()) {
    assert.ok(card.label && card.label !== "", `${card.key} 缺标签`);
  }
});
