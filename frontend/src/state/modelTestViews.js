const STATUS_ORDER = { error: 0, running: 1, success: 2, idle: 3 };

export function buildModelAdapterTestViewKey(adapter, requestHash) {
  return JSON.stringify([
    requestHash,
    adapter.modelID || "",
    adapter.displayName || adapter.modelID || "",
  ]);
}

export function buildProviderModelTestViews(
  providers,
  {
    toAdapters,
    getRequestHash,
    testResults = {},
    activeTests = {},
  },
) {
  const sourceProviders = Array.isArray(providers) ? providers : [];
  const resultsByID = testResults && typeof testResults === "object" ? testResults : {};
  const activeByKey = activeTests && typeof activeTests === "object" ? activeTests : {};
  const resultsByHash = new Map();
  for (const result of Object.values(resultsByID)) {
    if (result?.requestHash && !resultsByHash.has(result.requestHash)) {
      resultsByHash.set(result.requestHash, result);
    }
  }

  return sourceProviders.map((provider) => {
    const rows = toAdapters(provider).map((adapter) => {
      const requestHash = getRequestHash(adapter);
      const result = (adapter.id && resultsByID[adapter.id]) || resultsByHash.get(requestHash) || null;
      const activeKey = buildModelAdapterTestViewKey(adapter, requestHash);
      const running = Boolean(activeByKey[activeKey]) || result?.status === "running";
      return {
        adapter,
        result,
        running,
        status: running ? "running" : result?.status || "idle",
        // 当前配置的 hash：结果按渠道 ID 命中时，与它不一致说明配置已改动（C20 过期标记）。
        requestHash,
      };
    });

    const counts = { running: 0, failed: 0, passed: 0, idle: 0 };
    for (const row of rows) {
      if (row.status === "running") counts.running += 1;
      else if (row.status === "error") counts.failed += 1;
      else if (row.status === "success") counts.passed += 1;
      else counts.idle += 1;
    }

    return {
      providerKey: provider.id || `${provider.baseURL}-${provider.displayName}`,
      rows,
      orderedRows: [...rows].sort((left, right) => STATUS_ORDER[left.status] - STATUS_ORDER[right.status]),
      failedRows: rows.filter((row) => row.status === "error"),
      total: rows.length,
      ...counts,
    };
  });
}