const CACHE_COUNTER_FIELDS = [
  "observedCalls",
  "unknownCalls",
  "writeObservedCalls",
  "writeUnknownCalls",
  "completeObservedCalls",
  "observedInputTokens",
  "observedCacheReadTokens",
  "completeInputTokens",
  "completeCacheReadTokens",
  "completeCacheWriteTokens",
  "unknownPromptTokens",
  "legacyUnknownCalls",
  "legacyUnknownPromptTokens",
  "legacyInputTokens",
  "legacyCacheReadTokens",
  "legacyCacheWriteTokens",
];

function nonNegativeNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? Math.max(0, number) : 0;
}

export function ratio(numerator, denominator) {
  const top = nonNegativeNumber(numerator);
  const bottom = nonNegativeNumber(denominator);
  return bottom > 0 ? top / bottom : null;
}

export function emptyCacheMetrics() {
  return {
    observedCalls: 0,
    unknownCalls: 0,
    writeObservedCalls: 0,
    writeUnknownCalls: 0,
    completeObservedCalls: 0,
    observedInputTokens: 0,
    observedCacheReadTokens: 0,
    completeInputTokens: 0,
    completeCacheReadTokens: 0,
    completeCacheWriteTokens: 0,
    unknownPromptTokens: 0,
    legacyUnknownCalls: 0,
    legacyUnknownPromptTokens: 0,
    legacyInputTokens: 0,
    legacyCacheReadTokens: 0,
    legacyCacheWriteTokens: 0,
    hitRate: null,
    hitRateWithWrite: null,
    coverage: null,
    writeCoverage: null,
    completeCoverage: null,
    legacyHitRate: null,
  };
}

export function mergeCacheMetrics(sources) {
  const merged = emptyCacheMetrics();
  for (const source of sources || []) {
    for (const field of CACHE_COUNTER_FIELDS) {
      merged[field] += nonNegativeNumber(source?.[field]);
    }
  }

  const readCalls = merged.observedCalls + merged.unknownCalls;
  const writeCalls = merged.writeObservedCalls + merged.writeUnknownCalls;
  const providerCalls = Math.max(readCalls, writeCalls);
  merged.hitRate = ratio(
    merged.observedCacheReadTokens,
    merged.observedInputTokens + merged.observedCacheReadTokens,
  );
  merged.hitRateWithWrite = ratio(
    merged.completeCacheReadTokens,
    merged.completeInputTokens + merged.completeCacheReadTokens + merged.completeCacheWriteTokens,
  );
  merged.coverage = ratio(merged.observedCalls, readCalls);
  merged.writeCoverage = ratio(merged.writeObservedCalls, writeCalls);
  merged.completeCoverage = ratio(merged.completeObservedCalls, providerCalls);
  merged.legacyHitRate = ratio(
    merged.legacyCacheReadTokens,
    merged.legacyInputTokens + merged.legacyCacheReadTokens,
  );
  return merged;
}

export function cacheRateForScope(cache, includeCacheWrite) {
  return includeCacheWrite ? cache?.hitRateWithWrite ?? null : cache?.hitRate ?? null;
}

export function cacheCoverageForScope(cache, includeCacheWrite) {
  return includeCacheWrite ? cache?.completeCoverage ?? null : cache?.coverage ?? null;
}

export function observedTokensForScope(cache, includeCacheWrite) {
  if (includeCacheWrite) {
    return {
      input: nonNegativeNumber(cache?.completeInputTokens),
      cacheRead: nonNegativeNumber(cache?.completeCacheReadTokens),
      cacheWrite: nonNegativeNumber(cache?.completeCacheWriteTokens),
    };
  }
  return {
    input: nonNegativeNumber(cache?.observedInputTokens),
    cacheRead: nonNegativeNumber(cache?.observedCacheReadTokens),
    cacheWrite: 0,
  };
}