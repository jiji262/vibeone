import "./wailsSetup.mjs";
import test from "node:test";
import assert from "node:assert/strict";
import { createUsageApi } from "../src/services/usageApi.js";
import {
  customBoundsFromDates,
  datesFromCustomBounds,
  defaultUsageQuery,
  deleteScope,
  normalizeUsageQuery,
  queryFromRoute,
  queryToRoute,
  rangeBounds,
  toUsageParams,
} from "../src/state/usageQuery.js";

test("默认筛选使用系统时区并接受六种范围", () => {
  const timezone = "Asia/Shanghai";
  const query = defaultUsageQuery(new Date("2026-08-09T10:00:00Z"), timezone);
  assert.equal(query.range, "7d");
  assert.equal(query.timezone, timezone);
  assert.equal(query.pricingMode, "snapshot");
  assert.equal("fromUTC" in query, false);
  assert.equal("toUTC" in query, false);
  for (const range of ["today", "24h", "7d", "30d", "90d"]) {
    assert.equal(normalizeUsageQuery({ range }).range, range);
  }
  assert.equal(normalizeUsageQuery({ range: "custom", fromUTC: "2026-08-01T00:00:00Z", toUTC: "2026-08-02T00:00:00Z" }).range, "custom");
});

test("价格模式、provenance source 与设备筛选参与 canonical query 和 URL", () => {
  const query = normalizeUsageQuery({
    range: "30d", pricingMode: "current", provenanceSources: ["relay", "relay"], devices: ["mac", "mac"],
  });
  assert.equal(query.pricingMode, "current");
  assert.deepEqual(query.provenanceSources, ["relay"]);
  assert.deepEqual(query.devices, ["mac"]);
  assert.deepEqual(queryFromRoute(queryToRoute(query)), query);
  assert.equal(toUsageParams(query, new Date("2026-08-09T00:00:00Z")).pricingMode, "current");
  assert.equal(normalizeUsageQuery({ pricingMode: "invalid" }).pricingMode, "snapshot");
});

test("筛选去重并仅保留 UTC 自定义边界", () => {
  const query = normalizeUsageQuery({
    range: "custom",
    fromUTC: "2026-08-01T00:00:00+08:00",
    toUTC: "2026-08-02T00:00:00Z",
    tools: ["codex", "codex", " claude-code "],
    models: ["gpt-5", "gpt-5"],
    projects: ["work", "work"],
    terminals: ["t1", "t1"],
    captureLevels: ["transport_full", "transport_full"],
  });
  assert.deepEqual(query.tools, ["codex", "claude-code"]);
  assert.deepEqual(query.models, ["gpt-5"]);
  assert.deepEqual(query.projects, ["work"]);
  assert.deepEqual(query.terminals, ["t1"]);
  assert.deepEqual(query.captureLevels, ["transport_full"]);
  assert.equal(query.fromUTC, "2026-07-31T16:00:00.000Z");
  assert.equal(query.toUTC, "2026-08-02T00:00:00.000Z");
});

test("route 的 null、非字符串值不会变成 epoch 或筛选文本", () => {
  const query = queryFromRoute({
    range: "custom", fromUTC: null, toUTC: {}, tools: ["codex", null, 7], models: { id: "m" },
    projects: undefined, terminals: ["tty", false], captureLevels: "transport_full",
  });
  assert.equal(query.range, "7d");
  assert.deepEqual(query.tools, ["codex"]);
  assert.deepEqual(query.models, []);
  assert.deepEqual(query.projects, []);
  assert.deepEqual(query.terminals, ["tty"]);
  assert.deepEqual(query.captureLevels, ["transport_full"]);
  assert.equal("fromUTC" in query, false);
  assert.equal("toUTC" in query, false);
});

test("today 按选择的时区计算 UTC 日界线，滑动范围以当前时间结束", () => {
  const now = new Date("2026-08-09T10:15:30.000Z");
  const today = rangeBounds({ range: "today", timezone: "Asia/Shanghai" }, now);
  assert.deepEqual(today, { fromUTC: "2026-08-08T16:00:00.000Z", toUTC: "2026-08-09T10:15:30.000Z" });
  const recent = rangeBounds({ range: "24h", timezone: "Asia/Shanghai" }, now);
  assert.deepEqual(recent, { fromUTC: "2026-08-08T10:15:30.000Z", toUTC: "2026-08-09T10:15:30.000Z" });
});

test("DST 切换日仍使用当天午夜的切换前 offset", () => {
  const bounds = rangeBounds(
    { range: "today", timezone: "Australia/Sydney" },
    new Date("2026-10-04T04:00:00.000Z"),
  );
  assert.equal(bounds.fromUTC, "2026-10-03T14:00:00.000Z");
});

test("45 分钟时区也精确换算本地午夜", () => {
  const bounds = rangeBounds(
    { range: "today", timezone: "Australia/Eucla" },
    new Date("2026-08-09T10:00:00.000Z"),
  );
  assert.equal(bounds.fromUTC, "2026-08-08T15:15:00.000Z");
});

test("跳过午夜时返回目标本地日期最早有效 instant", () => {
  const bounds = rangeBounds(
    { range: "today", timezone: "America/Santiago" },
    new Date("2026-09-06T16:00:00.000Z"),
  );
  assert.equal(bounds.fromUTC, "2026-09-06T04:00:00.000Z");
});

test("Havana 的 DST 午夜跳变也取当天第一条有效记录", () => {
  const bounds = rangeBounds(
    { range: "today", timezone: "America/Havana" },
    new Date("2026-03-08T16:00:00.000Z"),
  );
  assert.equal(bounds.fromUTC, "2026-03-08T05:00:00.000Z");
});

test("预设范围每次按 now 重算且切换范围不保留旧边界", () => {
  const first = toUsageParams({ range: "7d", timezone: "UTC" }, new Date("2026-08-09T00:00:00Z"));
  const later = toUsageParams({ ...first, range: "30d" }, new Date("2026-09-01T00:00:00Z"));
  assert.equal("fromUTC" in normalizeUsageQuery(later), false);
  assert.equal(later.fromUTC, "2026-08-02T00:00:00.000Z");
  assert.equal(later.toUTC, "2026-09-01T00:00:00.000Z");
});

test("无效 custom 边界统一回退为可用默认范围", () => {
  const invalid = normalizeUsageQuery({ range: "custom", fromUTC: "nope", toUTC: "2026-08-01T00:00:00Z" });
  const reversed = normalizeUsageQuery({ range: "custom", fromUTC: "2026-08-02T00:00:00Z", toUTC: "2026-08-01T00:00:00Z" });
  assert.equal(invalid.range, "7d");
  assert.equal(reversed.range, "7d");
});

test("Dashboard、Bucket、导出共用同一个 canonical 参数", () => {
  const source = {
    range: "custom",
    fromUTC: "2026-08-01T00:00:00Z",
    toUTC: "2026-08-02T00:00:00Z",
    timezone: "UTC",
    tools: ["claude-code"],
    models: ["claude-sonnet"],
    projects: ["p"],
    terminals: ["t"],
    captureLevels: ["transport_full"],
  };
  const params = toUsageParams(source);
  assert.deepEqual(params, normalizeUsageQuery(source));
  assert.equal(params.captureLevels[0], "transport_full");
});

test("URL route 可往返 canonical query", () => {
  const query = normalizeUsageQuery({
    range: "30d", timezone: "Asia/Shanghai", tools: ["codex"], models: ["gpt-5"],
    projects: ["repo"], terminals: ["tty"], captureLevels: ["request_reported"],
  });
  const route = queryToRoute(query);
  assert.equal("fromUTC" in route, false);
  assert.equal("toUTC" in route, false);
  assert.deepEqual(queryFromRoute(route), query);
  assert.equal(queryFromRoute({ range: "nope" }).range, "7d");
});

test("删除只传 CursorHub identity", () => {
  assert.deepEqual(deleteScope(["request:r1", "session:s1"]), { identities: ["request:r1", "session:s1"] });
});

test("删除 scope 从 query helper 到 UsageService 保持 identity-only shape", async () => {
  let received;
  const api = createUsageApi({ DeleteUsage: async (scope) => { received = scope; return {}; } });

  await api.remove(deleteScope(["request:r1", "request:r1", " session:s1 "]));

  assert.deepEqual(received, { identities: ["request:r1", "session:s1"] });
  assert.equal("filter" in received, false);
});

test("自定义日期对转 UTC 界:迄日含当天;非法输入拒绝", () => {
  const bounds = customBoundsFromDates("2026-08-01", "2026-08-16");
  assert.ok(bounds);
  assert.ok(new Date(bounds.fromUTC).getTime() < new Date(bounds.toUTC).getTime());
  // 迄日次日零点:范围里应包含 2026-08-16 全天
  const span = new Date(bounds.toUTC).getTime() - new Date(bounds.fromUTC).getTime();
  assert.equal(span, 16 * 86400000);
  assert.equal(customBoundsFromDates("2026-08-16", "2026-08-01"), null); // 倒序
  assert.equal(customBoundsFromDates("2026-8-1", "2026-08-16"), null); // 非法格式
  assert.equal(customBoundsFromDates("", ""), null);
  // 同一天:含当天,合法
  assert.ok(customBoundsFromDates("2026-08-16", "2026-08-16"));
  // 往返一致
  const back = datesFromCustomBounds(bounds.fromUTC, bounds.toUTC);
  assert.deepEqual(back, { fromDate: "2026-08-01", toDate: "2026-08-16" });
});

test("normalize 接受自定义界并透传给 rangeBounds", () => {
  const bounds = customBoundsFromDates("2026-08-01", "2026-08-16");
  const query = normalizeUsageQuery({ range: "custom", ...bounds });
  assert.equal(query.range, "custom");
  const resolved = rangeBounds(query);
  assert.equal(resolved.fromUTC, bounds.fromUTC);
  assert.equal(resolved.toUTC, bounds.toUTC);
});
