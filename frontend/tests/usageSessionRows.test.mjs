import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createSessionDetailController, sessionRow, sessionListQuery } from "../src/components/usage/usageRows.js";
import { transportFilter } from "../src/state/usageDashboard.js";
import { toUsageParams } from "../src/state/usageQuery.js";

test("Session 行保留 native identity、父边与捕获等级", () => {
  assert.deepEqual(
    sessionRow({ id: "s1", sourceTool: "codex", nativeSessionID: "n1", parentID: "p1", captureLevel: "session_only" }),
    { id: "s1", source: "codex", nativeID: "n1", parentID: "p1", captureLevel: "session_only" },
  );
});

test("Session 查询将共享筛选包进稳定 cursor 分页契约", () => {
  const filter = { fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z", timezone: "UTC" };
  assert.deepEqual(sessionListQuery(filter, "next-session", 25), { filter, cursor: "next-session", limit: 25 });
});

function deferred() {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
}

test("重置 Session 明细会失效迟到响应并立即清除 loading", async () => {
  const pending = deferred();
  const state = { detail: { id: "old" }, loading: false, error: "old error" };
  const controller = createSessionDetailController({ session: () => pending.promise }, (patch) => Object.assign(state, patch));
  const loading = controller.open("s1");
  controller.reset();
  assert.deepEqual(state, { detail: null, loading: false, error: "" });
  pending.resolve({ id: "late" });
  await loading;
  assert.deepEqual(state, { detail: null, loading: false, error: "" });
});

test("Session 请求使用 Go transport filter，并将 aggregation version 放在 wrapper 顶层", () => {
  const uiQuery = {
    range: "custom", timezone: "UTC", pricingMode: "current", fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z",
    tools: ["codex"], models: [], projects: [], terminals: [], captureLevels: [], aggregationVersion: "v2",
  };
  const query = sessionListQuery(transportFilter(toUsageParams(uiQuery)), "cursor", 25, uiQuery.aggregationVersion);
  assert.deepEqual(query, {
    filter: {
      fromUTC: "2026-08-01T00:00:00.000Z", toUTC: "2026-08-02T00:00:00.000Z", timezone: "UTC", pricingMode: "current",
      tools: ["codex"], provenanceSources: [], models: [], projects: [], devices: [], terminals: [], captureLevels: [],
    },
    cursor: "cursor", limit: 25, aggregationVersion: "v2",
  });
  assert.equal("range" in query.filter, false);
});

test("Dashboard selectedId 只触发一次惰性 Session 明细读取，并在 query reset 时失效", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageSessions.vue", import.meta.url), "utf8");
  assert.match(source, /selectedId:\s*\{\s*type:\s*String/);
  assert.match(source, /watch\(\(\) => props\.selectedId,/);
  assert.match(source, /requestedSessionID\s*=\s*""/);
  assert.match(source, /detailController\.reset\(\)/);
});

test("Sessions 卸载会失效列表与明细的迟到响应", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageSessions.vue", import.meta.url), "utf8");
  assert.match(source, /import \{ computed, onBeforeUnmount, ref, watch \} from "vue"/);
  assert.match(source, /onBeforeUnmount\(\(\) => \{\s*requestVersion \+= 1;\s*detailController\.invalidate\(\);\s*\}\)/);
});

test("Session 明细错误可对同一 Session 重试", async () => {
  const panel = await readFile(new URL("../src/components/usage/UsageSessionPanel.vue", import.meta.url), "utf8");
  const sessions = await readFile(new URL("../src/components/usage/UsageSessions.vue", import.meta.url), "utf8");
  assert.match(panel, /defineEmits\(\["close", "retry"/);
  assert.match(panel, /@click="emit\('retry'\)"/);
  assert.match(sessions, /async function retrySession\(\) \{[\s\S]*requestedSessionID = "";[\s\S]*openSession\(id\)/);
});

test("Session pane result 抢占迟到请求时结束 loading，挂载缓存结果不再发重复请求", async () => {
  const source = await readFile(new URL("../src/components/usage/UsageSessions.vue", import.meta.url), "utf8");
  assert.match(source, /function applyPaneResult\(value\) \{[\s\S]*requestVersion \+= 1;[\s\S]*loading\.value = false;/);
  assert.match(source, /watch\(\(\) => props\.paneResult, applyPaneResult, \{ immediate: true \}\);/);
  assert.match(source, /refreshRevision:\s*\{ type: \[String, Number\]/);
  assert.match(source, /watch\(\(\) => props\.refreshRevision, \(\) => applyPaneResult\(props\.paneResult\)\);/);
  assert.match(source, /if \(!initialPaneResult\) void loadPage\(true\);/);
  assert.ok(source.indexOf("let firstQuery = true;") < source.indexOf("watch(() => props.paneResult"));
});
