import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import {
  localDonutModel,
  localHeatmapModel,
  localKpiRows,
  localRecordRows,
  localTrendModel,
  recordsPagerText,
} from "../src/state/usageLocalModel.js";

function bucket(iso, tokens, cost) {
  return {
    startAt: iso,
    estimatedCostMicroUsd: cost,
    kpis: { tokenUsage: tokens, activeSeconds: 60 },
  };
}

const TOKENS = { inputNonCached: 100, outputNonReasoning: 40, outputReasoning: 10, inputCacheRead: 50 };

test("趋势 ≤45 天按日出柱,标题为每日趋势,token 档三段堆叠", () => {
  const model = localTrendModel([
    bucket("2026-08-09T00:00:00Z", TOKENS, 1_000_000),
    bucket("2026-08-10T00:00:00Z", TOKENS, 2_000_000),
  ], "token", "UTC");
  assert.equal(model.title, "每日趋势");
  assert.equal(model.weekly, false);
  assert.equal(model.bars.length, 2);
  assert.equal(model.bars[0].label, "8/9");
  assert.deepEqual(model.bars[0].segments.map((s) => s.name), ["输出", "输入", "缓存"]);
  assert.equal(model.bars[0].total, 200);
});

test("趋势 >45 天按周聚合,标签为周区间,标题为每周趋势", () => {
  const buckets = [];
  for (let day = 0; day < 60; day++) {
    const date = new Date(Date.UTC(2026, 5, 1 + day));
    buckets.push(bucket(date.toISOString(), TOKENS, 0));
  }
  const model = localTrendModel(buckets, "token", "UTC");
  assert.equal(model.title, "每周趋势");
  assert.ok(model.weekly);
  assert.ok(model.bars.length >= 8 && model.bars.length <= 10, `weekly bars = ${model.bars.length}`);
  assert.match(model.bars[0].label, /^\d+\/\d+-\d+\/\d+$/);
});

test("费用档单段,金额从微美元换算", () => {
  const model = localTrendModel([bucket("2026-08-09T00:00:00Z", TOKENS, 2_500_000)], "cost", "UTC");
  assert.equal(model.bars[0].segments.length, 1);
  assert.equal(model.bars[0].total, 2.5);
});

test("热力图 7×24,级别按最大值线性分 6 级,空格为 0", () => {
  const cells = [
    { startAt: "2026-08-09T09:00:00Z", hour: 9, kpis: { tokenUsage: TOKENS } },
    { startAt: "2026-08-10T21:00:00Z", hour: 21, kpis: { tokenUsage: { inputNonCached: 10 } } },
  ];
  const model = localHeatmapModel(cells, "token", "UTC");
  assert.equal(model.rows.length, 7);
  assert.equal(model.rows[0].cells.length, 24);
  assert.equal(model.rows[0].cells[9].level, 5); // 周日 09 点是最大值
  assert.ok(model.rows[1].cells[21].level >= 1);
  assert.equal(model.rows[3].cells[0].level, 0);
  assert.equal(model.rows[0].cells[9].label, "周日 09:00-10:00");
});

test("热力格带 hover 明细:时段/口径数值/占全范围比例,空格说无用量", () => {
  const cells = [
    { startAt: "2026-08-09T09:00:00Z", hour: 9, kpis: { tokenUsage: { inputNonCached: 300 } } },
    { startAt: "2026-08-10T21:00:00Z", hour: 21, kpis: { tokenUsage: { inputNonCached: 100 } } },
  ];
  const model = localHeatmapModel(cells, "token", "UTC");
  assert.equal(model.metricLabel, "Token");
  assert.equal(model.total, 400);
  const hot = model.rows[0].cells[9];
  assert.equal(hot.valueText, "300");
  assert.equal(hot.shareText, "75.0%");
  assert.equal(model.rows[1].cells[21].shareText, "25.0%");
  const empty = model.rows[3].cells[0];
  assert.equal(empty.valueText, "无用量");
  assert.equal(empty.shareText, "0.0%");
  // 23 点跨到次日 0 点,标签不能写成 24:00
  assert.equal(model.rows[0].cells[23].label, "周日 23:00-00:00");
});

test("热力格全空时占比不除零", () => {
  const model = localHeatmapModel([], "cost", "UTC");
  assert.equal(model.total, 0);
  assert.equal(model.metricLabel, "费用");
  assert.equal(model.rows[0].cells[0].shareText, "0%");
});

test("环形分布取 top6+其他,份额相加为 100%", () => {
  const rankings = Array.from({ length: 8 }, (_, index) => ({
    dimension: "model",
    key: `model-${index}`,
    kpis: { tokenUsage: { inputNonCached: 100 - index * 10 } },
  }));
  const model = localDonutModel(rankings, "model", "token");
  assert.equal(model.segments.length, 7); // 6 + 其他
  assert.equal(model.segments.at(-1).key, "其他");
  // 每段自带 SVG 弧长参数(见 usageChartHover),扇区才能各自 hover
  assert.ok(model.segments.every((segment) => typeof segment.dashArray === "string"));
  assert.equal(model.segments[0].dashOffset, 0);
  const shares = model.segments.reduce((sum, segment) => sum + parseFloat(segment.shareText), 0);
  assert.ok(Math.abs(shares - 100) < 0.5, `shares=${shares}`);
});

test("环形分布费用档用 ranking 的估价,未定价条目不出现", () => {
  const rankings = [
    { dimension: "tool", key: "claude-code", estimatedCostMicroUsd: 3_000_000, kpis: {} },
    { dimension: "tool", key: "codex", estimatedCostMicroUsd: null, kpis: {} },
  ];
  const model = localDonutModel(rankings, "tool", "cost");
  assert.equal(model.segments.length, 1);
  assert.equal(model.segments[0].key, "claude-code");
});

test("KPI 折成 2×5,按一色一义取色,未知值显示 —", () => {
  const rows = localKpiRows([
    { key: "estimated_cost_micro_usd", value: 1_234_000, known: true },
    { key: "tokens", value: 1000, known: true },
  ]);
  assert.equal(rows.length, 2);
  assert.equal(rows[0].length, 5);
  assert.equal(rows[1].length, 5);
  assert.equal(rows[0][0].tone, "text-cost-ink"); // 费用 → cost
  assert.equal(rows[0][4].tone, "text-cache-ink"); // 缓存 Token → cache
  assert.equal(rows[1][0].tone, "text-ink"); // 活跃时长不占角色色
  assert.match(rows[0][0].value, /^\$1\.23/);
  assert.equal(rows[1][2].value, "—"); // sessions 缺失
});

test("部分定价时显示已知费用下限与未定价次数，不伪装成完整总价", () => {
  const rows = localKpiRows([
    { key: "estimated_cost_micro_usd", value: 16_931_440_000, known: false },
  ], {
    knownCostMicroUsd: 16_931_440_000,
    priceCoverage: { pricedAttempts: 105_796, totalAttempts: 106_187 },
  });
  const cost = rows[0][0];
  assert.equal(cost.costState, "partial");
  assert.match(cost.value, /^≥\$16,?931\.44$/);
  assert.deepEqual(cost.details, ["未定价 391 次"]);
  assert.match(cost.note, /完整费用的下限/);
});

test("空区间或完全未定价时保持费用未知，不显示虚假的零元下限；空区间不标成未定价", () => {
  for (const [priceCoverage, costState] of [
    [{ pricedAttempts: 0, totalAttempts: 0 }, ""],
    [{ pricedAttempts: 0, totalAttempts: 12 }, "unpriced"],
  ]) {
    const cost = localKpiRows([
      { key: "estimated_cost_micro_usd", value: 0, known: false },
    ], { knownCostMicroUsd: 0, priceCoverage })[0][0];
    assert.equal(cost.value, "—");
    assert.equal(cost.costState, costState);
    assert.deepEqual(cost.details, []);
  }
});

test("记录行格式化:日期中文、缓存为 0 显示 —、未定价费用显示 —", () => {
  const rows = localRecordRows([
    { date: "2026-08-14", sourceTool: "claude-code", model: "claude-opus-5",
      inputTokens: 1000, outputTokens: 200, cacheTokens: 0, estimatedCostMicroUsd: null },
  ]);
  assert.equal(rows[0].dateText, "8月14日");
  assert.equal(rows[0].cacheText, "—");
  assert.equal(rows[0].costText, "—");
});

test("分页文案与 vibecafe 同款", () => {
  assert.equal(recordsPagerText(0, 100, 1106), "显示 1-100 条, 共 1106 条");
  assert.equal(recordsPagerText(0, 0, 0), "暂无记录");
});

test("hover 明细与 vibecafe 同款:总 Token/输入/输出/缓存 全量数字 + 绿色费用", () => {
  const model = localTrendModel([
    bucket("2026-08-11T00:00:00Z", { inputNonCached: 114_045_639, outputNonReasoning: 13_872_722,
      inputCacheRead: 4_329_662_577 }, 2_789_170_000),
  ], "token", "UTC");
  const detail = model.bars[0].detail;
  const byLabel = Object.fromEntries(detail.map((row) => [row.label, row]));
  assert.equal(byLabel["总 Token"].value, "4,457,580,938");
  assert.equal(byLabel["输入"].value, "114,045,639");
  assert.equal(byLabel["输出"].value, "13,872,722");
  assert.equal(byLabel["缓存"].value, "4,329,662,577");
  assert.equal(byLabel["费用"].tone, "cost");
  assert.match(byLabel["费用"].value, /^\$2,?789\.17|^\$2789\.17/);
});

test("hover 明细在费用未知时不出费用行", () => {
  const model = localTrendModel([bucket("2026-08-11T00:00:00Z", TOKENS, null)], "cost", "UTC");
  assert.ok(!model.bars[0].detail.some((row) => row.label === "费用"));
});
