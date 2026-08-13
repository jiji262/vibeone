import test from "node:test";
import assert from "node:assert/strict";
import { chartBucket } from "../src/state/usageDashboard.js";

const bucket = {
  bucketStartUTC: "2026-08-01T00:00:00Z",
  bucketEndUTC: "2026-08-02T00:00:00Z",
  timezone: "Asia/Shanghai",
  aggregationVersion: "v1",
};

test("图表下钻保留服务端覆盖率、known 与局部 gaps", () => {
  assert.deepEqual(chartBucket({
    startAt: bucket.bucketStartUTC,
    endAt: bucket.bucketEndUTC,
    timezone: bucket.timezone,
    aggregationVersion: bucket.aggregationVersion,
    priceCoverage: { pricedAttempts: 1, totalAttempts: 2 },
    known: false,
    gaps: [{ id: "bucket-gap" }],
  }), {
    bucketStartUTC: bucket.bucketStartUTC,
    bucketEndUTC: bucket.bucketEndUTC,
    timezone: bucket.timezone,
    aggregationVersion: bucket.aggregationVersion,
    priceCoverage: { pricedAttempts: 1, totalAttempts: 2 },
    known: false,
    gaps: [{ id: "bucket-gap" }],
  });
});

import { trendSeries, TREND_METRICS } from "../src/components/usage/usageChartModel.js";

const trendBuckets = [
  { startAt: "2026-08-06T00:00:00Z", estimatedCostMicroUsd: 1_000_000,
    kpis: { activeSeconds: 60, tokenUsage: { inputNonCached: 100, inputCacheRead: 300, outputNonReasoning: 100 } } },
  { startAt: "2026-08-07T00:00:00Z", estimatedCostMicroUsd: 3_000_000,
    kpis: { activeSeconds: 120, tokenUsage: { inputNonCached: 200, inputCacheRead: 600, outputNonReasoning: 200 } } },
];

test("token 视图按 输出/输入/缓存 三段堆叠，且和不超过 100", () => {
  const series = trendSeries(trendBuckets, "token");
  assert.equal(series.length, 2);
  for (const point of series) {
    const sum = point.segments.reduce((total, segment) => total + segment.height, 0);
    assert.ok(sum <= 100.001, `堆叠高度和 ${sum} 超过 100`);
    assert.deepEqual(point.segments.map((segment) => segment.key), ["output", "input", "cache"]);
  }
  // 第二根柱是最高的，应该顶满
  const tallest = series[1].segments.reduce((total, segment) => total + segment.height, 0);
  assert.ok(tallest > 99, `最高柱只到 ${tallest}`);
});

test("cost 视图只有一段，用 estimatedCostMicroUsd", () => {
  const series = trendSeries(trendBuckets, "cost");
  assert.equal(series[0].segments.length, 1);
  assert.equal(series[0].segments[0].key, "cost");
  assert.ok(series[1].segments[0].height > series[0].segments[0].height);
});

test("duration 视图只有一段，用 activeSeconds", () => {
  const series = trendSeries(trendBuckets, "duration");
  assert.equal(series[0].segments[0].key, "duration");
  assert.ok(series[1].segments[0].height > series[0].segments[0].height);
});

test("三个指标标签固定为 Token / 费用 / 时长", () => {
  assert.deepEqual(TREND_METRICS.map((item) => item[1]), ["Token", "费用", "时长"]);
});

test("空输入不炸", () => {
  assert.deepEqual(trendSeries([], "token"), []);
  assert.deepEqual(trendSeries(null, "token"), []);
});
