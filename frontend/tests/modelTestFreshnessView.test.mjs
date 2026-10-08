import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync } from "node:fs";
import { mount, textOf } from "./vueMount.mjs";

// 加载钩子必须先于组件解析注册，所以用动态 import。
const { default: ModelTestFreshness } = await import("../src/components/providers/ModelTestFreshness.vue");

const MINUTE = 60_000;
const DAY = 24 * 60 * MINUTE;

function row(overrides = {}, resultOverrides = {}) {
  const testedAt = new Date(Date.now() - 5 * MINUTE).toISOString();
  return {
    status: "success",
    result: { status: "success", requestHash: "h", testedAt, ...resultOverrides },
    ...overrides,
  };
}

function renderedText(props) {
  const { root, unmount } = mount(ModelTestFreshness, props);
  const text = textOf(root).trim();
  unmount();
  return text;
}

test("新结果只显示测于多久前", () => {
  assert.equal(renderedText({ row: row() }), "测于 5 分钟前");
});

test("超过 7 天的结果多一个灰色「结果较旧」", () => {
  const old = new Date(Date.now() - 8 * DAY).toISOString();
  assert.equal(renderedText({ row: row({}, { testedAt: old }) }), "测于 8 天前 结果较旧");
});

// 匹配按 requestHash，配置改动后行回到待检测（C20 设计第 3 点），所以没有「配置已改动」这一档。
test("结果的 hash 与行不一致也只看时间，不另加标记", () => {
  assert.equal(renderedText({ row: row({ requestHash: "changed" }) }), "测于 5 分钟前");
});

test("失败结果同样显示；检测中、待检测不显示", () => {
  assert.equal(renderedText({ row: row({ status: "error" }, { status: "error" }) }), "测于 5 分钟前");
  assert.equal(renderedText({ row: row({ status: "running" }) }), "");
  assert.equal(renderedText({ row: { status: "idle", result: null } }), "");
});

test("模型页在成功行与失败行都挂上测试时间", () => {
  const source = readFileSync(new URL("../src/views/Models.vue", import.meta.url), "utf8");
  const mounts = source.match(/<ModelTestFreshness :row="row" \/>/g) || [];
  assert.equal(mounts.length, 2);
});
