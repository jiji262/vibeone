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
