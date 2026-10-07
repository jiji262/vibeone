import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  REQUEST_CLASS_LABELS,
  REQUEST_ORIGIN_LABELS,
  formatSummaryTime,
  requestClassLabel,
  summaryChannelLabel,
} from "../src/state/requestDiagnostics.js";

// 分类闭集只在 Go 的 internal/reqdiag/class.go 定义;界面映射表必须与之逐项一致,
// 漏一个分类界面就会显示裸英文,多一个就是死文案。
const classSource = readFileSync(new URL("../../internal/reqdiag/class.go", import.meta.url), "utf8");

function goConstants(typeName) {
  const pattern = new RegExp(`\\b\\w+\\s+${typeName}\\s*=\\s*"([a-z_]+)"`, "g");
  return [...classSource.matchAll(pattern)].map((match) => match[1]).sort();
}

test("界面分类文案与 Go 闭集逐项一致", () => {
  const goClasses = goConstants("Class");
  assert.ok(goClasses.length >= 10, "未能从 class.go 读到分类常量,正则可能失效");
  assert.deepEqual(Object.keys(REQUEST_CLASS_LABELS).sort(), goClasses);
});

test("界面来源文案与 Go 闭集逐项一致", () => {
  assert.deepEqual(Object.keys(REQUEST_ORIGIN_LABELS).sort(), goConstants("Origin"));
});

test("未知分类原样显示,不吞掉信息", () => {
  assert.equal(requestClassLabel("brand_new_class"), "brand_new_class");
  assert.equal(String(requestClassLabel("connect_failed")), "连不上上游");
});

test("渠道名按 Provider ID 或 Cursor 渠道 ID 反查配置", () => {
  const providers = [{ id: "p1", displayName: "主渠道" }];
  const modelAdapters = [{ id: "c1", displayName: "Cursor 渠道" }];
  assert.equal(summaryChannelLabel({ providerId: "p1" }, providers, modelAdapters), "主渠道");
  assert.equal(summaryChannelLabel({ channelId: "c1" }, providers, modelAdapters), "Cursor 渠道");
  assert.equal(summaryChannelLabel({ channelId: "gone" }, providers, modelAdapters), "");
});

test("时间显示为本地 月-日 时:分:秒,非法时间为空", () => {
  const at = new Date(2026, 9, 7, 8, 5, 3).toISOString();
  assert.equal(formatSummaryTime(at), "10-07 08:05:03");
  assert.equal(formatSummaryTime("not-a-time"), "");
});
