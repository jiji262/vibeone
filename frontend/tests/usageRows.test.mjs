import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createDebouncedRequestLoader, createRequestExplorer, createSearchTextSync, paneResultPage, requestNavigation, requestRow, requestListQuery } from "../src/components/usage/usageRows.js";
import { transportFilter } from "../src/state/usageDashboard.js";
import { toUsageParams } from "../src/state/usageQuery.js";

test("逻辑请求计一次而 billable attempts 可多次", () => {
  const row = requestRow({ id: "r1", attemptCount: 3, status: "failed", estimatedCost: null });
  assert.equal(row.requestCount, 1);
  assert.equal(row.attemptCount, 3);
  assert.equal(row.costText, "—");
});

test("请求查询将 shared filter、cursor 和全文关键词分到唯一入口", () => {
  const filter = { fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z", timezone: "UTC" };
  assert.deepEqual(requestListQuery(filter, "", "r-next", 25), { filter, cursor: "r-next", limit: 25 });
  assert.deepEqual(requestListQuery(filter, "failure", "search-next", 25), { filter, text: "failure", cursor: "search-next", limit: 25 });
});

test("搜索仅在 250ms 后调用一个查询入口且不读取 artifact", async () => {
  const calls = [];
  const explorer = createRequestExplorer({
    requests: async (query) => { calls.push(["requests", query]); return { items: [] }; },
    search: async (query) => { calls.push(["search", query]); return { items: [] }; },
    artifact: async () => { calls.push(["artifact"]); return {}; },
  }, { delay: 8 });
  await explorer.load({ timezone: "UTC" }, "");
  assert.deepEqual(calls.map(([name]) => name), ["requests"]);
  calls.length = 0;
  await explorer.load({ timezone: "UTC" }, "needle");
  assert.deepEqual(calls.map(([name]) => name), ["search"]);
});


test("搜索框将连续输入收敛为最后一次 250ms 搜索", async () => {
  const values = [];
  const load = createDebouncedRequestLoader((value) => values.push(value), 8);
  load("n");
  load("ne");
  load("needle");
  assert.deepEqual(values, []);
  await new Promise((resolve) => setTimeout(resolve, 14));
  assert.deepEqual(values, ["needle"]);
});

test("请求延迟保留端到端毫秒精度", () => {
  const row = requestRow({
    id: "r-ms",
    startedAt: "2026-08-09T00:00:00.000Z",
    endedAt: "2026-08-09T00:00:00.875Z",
  });
  assert.equal(row.latencyMillis, 875);
  assert.equal(row.latencyText, "875ms");
});

test("Request 查询使用 Go transport filter，aggregation version 不混入 filter", () => {
  const uiQuery = {
    range: "custom", timezone: "UTC", pricingMode: "snapshot", fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z",
    tools: ["claude-code"], models: [], projects: [], terminals: [], captureLevels: [], aggregationVersion: "bucket-v1",
  };
  const query = requestListQuery(transportFilter(toUsageParams(uiQuery)), "needle", "cursor", 25, uiQuery.aggregationVersion);
  assert.equal(query.filter.fromUTC, "2026-08-01T00:00:00.000Z");
  assert.equal(query.filter.pricingMode, "snapshot");
  assert.equal(query.filter.range, undefined);
  assert.equal(query.aggregationVersion, "bucket-v1");
  assert.equal(query.text, "needle");
});

test("Dashboard query prop 只驱动一次列表刷新，不向父层回写 query", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  assert.doesNotMatch(source, /update:query/);
  assert.doesNotMatch(source, /routeQuery/);
  assert.match(source, /function refreshForQuery\(\) \{\s*stableFilter = null;[\s\S]*if \(!initialPaneResult\) loadPage\(true\);/);
});

test("Requests 与搜索框卸载时不会让迟到查询或 debounce 写回", async () => {
  const requests = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  const search = await readFile(new URL("../src/components/usage/UsageSearchBox.vue", import.meta.url), "utf8");
  assert.match(requests, /import \{ computed, onBeforeUnmount, ref, watch \} from "vue"/);
  assert.match(requests, /onBeforeUnmount\(\(\) => \{\s*requestVersion \+= 1;\s*\}\)/);
  assert.match(search, /onBeforeUnmount\(\(\) => \{\s*if \(timeoutID !== null\) clearTimeout\(timeoutID\);\s*\}\)/);
});

test("URL search 的外部 back/forward 刷新一次，组件自身回写不重复加载", async () => {
  const sync = createSearchTextSync();
  let text = "";
  let loads = 0;
  const load = () => { loads += 1; };

  text = "needle";
  sync.local(text);
  load();
  assert.equal(sync.shouldReload("needle", text), false);
  assert.equal(loads, 1);

  assert.equal(sync.shouldReload("", text), true);
  text = "";
  load();
  assert.equal(loads, 2);
  const source = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  assert.match(source, /watch\(\(\) => props\.searchText, \(value\) => \{\s*if \(!searchTextSync\.shouldReload\(value, text\.value\)\) return;\s*text\.value = value;\s*searchPending\.value = false;\s*loadPage\(true\);/);
});

test("搜索结果只为可确认的实体构建安全下钻路由", () => {
  assert.deepEqual(requestNavigation({ id: "s1", entityType: "session" }), { name: "usage-session", id: "s1" });
  assert.deepEqual(requestNavigation({ id: "r1", entityType: "request" }), { name: "usage-request-detail", id: "r1" });
  assert.deepEqual(requestNavigation({ id: "a1", entityType: "attempt", requestID: "r1" }), { name: "usage-request-detail", id: "r1" });
  assert.equal(requestNavigation({ id: "a1", entityType: "attempt" }), null);
  assert.equal(requestNavigation({ id: "artifact-1", entityType: "artifact" }), null);
});

test("Requests 在 debounce 中冻结分页，失败保留列表并提供重试", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  assert.match(source, /function stageSearch\(value\) \{\s*requestVersion \+= 1;\s*text\.value = value;\s*searchPending\.value = true;\s*nextCursor\.value = "";/);
  assert.match(source, /:disabled="loading \|\| searchPending"/);
  assert.match(source, /function retry\(\) \{\s*loadPage\(true\);\s*\}/);
  assert.doesNotMatch(source, /if \(reset\) \{[\s\S]{0,300}items\.value = \[\]/);
});

test("usage:updated 与重连后的 pane result 直接替换当前列表，不触发二次查询", () => {
  const updated = paneResultPage({ items: [{ id: "event" }], nextCursor: "event-cursor" });
  const reconnected = paneResultPage({ items: [{ id: "reconnected" }], nextCursor: "" });
  assert.deepEqual(updated, { items: [{ id: "event" }], nextCursor: "event-cursor" });
  assert.deepEqual(reconnected, { items: [{ id: "reconnected" }], nextCursor: "" });
  assert.equal(paneResultPage(null), null);
});

test("pane result 抢占迟到请求时结束 loading，挂载缓存结果不再发重复请求", async () => {
  const requests = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  assert.match(requests, /function applyPaneResult\(value\) \{[\s\S]*requestVersion \+= 1;[\s\S]*loading\.value = false;/);
  assert.match(requests, /watch\(\(\) => props\.paneResult, applyPaneResult, \{ immediate: true \}\);/);
  assert.match(requests, /if \(!initialPaneResult\) loadPage\(true\);/);
  assert.ok(requests.indexOf("let firstQuery = true;") < requests.indexOf("watch(() => props.paneResult"));
});

test("全文搜索收到实时 revision 时仅重跑 SearchUsage，输入 debounce 中不抢跑", async () => {
  const requests = await readFile(new URL("../src/components/usage/UsageRequests.vue", import.meta.url), "utf8");
  assert.match(requests, /refreshRevision:\s*\{ type: \[String, Number\]/);
  assert.match(requests, /function refreshSearchForRealtime\(\) \{\s*if \(!text\.value\.trim\(\)\) return applyPaneResult\(props\.paneResult\);\s*if \(!searchPending\.value\) loadPage\(true\);\s*\}/);
  assert.match(requests, /watch\(\(\) => props\.refreshRevision, refreshSearchForRealtime\);/);
});

test("外部 URL 搜索更新会取消旧 debounce，避免旧输入重新发起搜索", async () => {
  const search = await readFile(new URL("../src/components/usage/UsageSearchBox.vue", import.meta.url), "utf8");
  assert.match(search, /watch\(\(\) => props\.modelValue, \(value\) => \{\s*if \(value === text\.value\) return;\s*if \(timeoutID !== null\) clearTimeout\(timeoutID\);\s*timeoutID = null;\s*text\.value = value;/);
});
