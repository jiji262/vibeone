import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// 仓库没有 Vue 组件挂载测试设施,这里对挂载点与取数做定向静态断言。
function source(relativePath) {
  return readFileSync(new URL(relativePath, import.meta.url), "utf8");
}

test("接管页按当前客户端挂载最近失败区块", () => {
  const view = source("../src/views/TakeoverClient.vue");
  assert.match(view, /<RecentFailures [^>]*:client-id="clientId"/);
});

test("Cursor 页概览挂载 cursor 的最近失败区块", () => {
  const view = source("../src/views/CursorClient.vue");
  const overview = view.slice(view.indexOf(`<template v-if="activeTab === 'overview'">`), view.indexOf("<UsagePanel"));
  assert.match(overview, /<RecentFailures client-id="cursor" \/>/);
});

test("区块只读 Go 侧已脱敏的摘要,按 clientId 拉取", () => {
  const component = source("../src/components/diagnostics/RecentFailures.vue");
  assert.match(component, /getRecentRequestSummaries\(props\.clientId\)/);
  assert.doesNotMatch(component, /requestBody|apiKey/);
});
