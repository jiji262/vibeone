import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  cacheCoverageForScope,
  cacheRateForScope,
  mergeCacheMetrics,
  observedTokensForScope,
} from "../src/state/cacheMetrics.js";

const usageCardPath = fileURLToPath(new URL("../src/components/usage/UsageCacheCard.vue", import.meta.url));
const cursorCardsPath = fileURLToPath(new URL("../src/components/cursor/CursorStatCards.vue", import.meta.url));
const appStatePath = fileURLToPath(new URL("../src/state/appState.js", import.meta.url));

test("unknown 调用不进入 observed 命中率分母", () => {
  const cache = mergeCacheMetrics([{
    observedCalls: 1,
    unknownCalls: 1,
    observedInputTokens: 100,
    observedCacheReadTokens: 300,
    unknownPromptTokens: 900,
  }]);

  assert.equal(cache.hitRate, 0.75);
  assert.equal(cache.coverage, 0.5);
  assert.equal(cache.unknownPromptTokens, 900);
});

test("Provider 显式报告 cache zero 仍是可观测调用", () => {
  const cache = mergeCacheMetrics([{
    observedCalls: 1,
    observedInputTokens: 100,
    observedCacheReadTokens: 0,
  }]);

  assert.equal(cache.hitRate, 0);
  assert.equal(cache.coverage, 1);
});

test("计入 cache write 时只使用完整可观测子集", () => {
  const cache = mergeCacheMetrics([{
    observedCalls: 3,
    unknownCalls: 1,
    writeObservedCalls: 1,
    writeUnknownCalls: 3,
    completeObservedCalls: 1,
    observedInputTokens: 300,
    observedCacheReadTokens: 400,
    completeInputTokens: 100,
    completeCacheReadTokens: 100,
    completeCacheWriteTokens: 50,
  }]);

  assert.equal(cacheRateForScope(cache, false), 4 / 7);
  assert.equal(cacheRateForScope(cache, true), 0.4);
  assert.equal(cacheCoverageForScope(cache, false), 0.75);
  assert.equal(cacheCoverageForScope(cache, true), 0.25);
  assert.deepEqual(observedTokensForScope(cache, true), {
    input: 100,
    cacheRead: 100,
    cacheWrite: 50,
  });
});

test("缓存 UI 消费 schema 4 窗口和 presence，而不是 raw token 重算", () => {
  const usageCard = readFileSync(usageCardPath, "utf8");
  const cursorCards = readFileSync(cursorCardsPath, "utf8");
  const appState = readFileSync(appStatePath, "utf8");

  assert.match(usageCard, /cacheWindows\.last24Hours/);
  assert.match(usageCard, /cacheWindows\.last7Days/);
  assert.match(usageCard, /writeCoverage/);
  assert.match(cursorCards, /recentCache\?\.lastN/);
  assert.doesNotMatch(cursorCards, /cacheHitRates\(tokens\.value\)/);
  assert.match(appState, /cache: normalizeHomeCacheMetrics\(raw\.cache\)/);
  assert.match(appState, /recentCache: normalizeHomeCacheWindows\(raw\.recentCache\)/);
});