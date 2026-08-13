import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const source = await readFile(new URL("../src/components/usage/UsageFilters.vue", import.meta.url), "utf8");

test("时间窗仍是六档，标签不变", () => {
  for (const label of ["今天", "24H", "7D", "30D", "90D", "自定义"]) {
    assert.ok(source.includes(`"${label}"`), `缺时间窗 ${label}`);
  }
});

test("筛选控件改成胶囊形", () => {
  assert.ok(source.includes("rounded-full"), "筛选栏没有胶囊形控件");
});

test("模板禁止裸 hex，颜色必须走 token", () => {
  const template = source.slice(source.indexOf("<template>"));
  const hex = template.match(/#[0-9a-fA-F]{3,8}\b/g) || [];
  assert.deepEqual(hex, [], `模板出现裸 hex: ${hex.join(", ")}`);
});

test("五类维度筛选一个都不能少", () => {
  for (const key of ["tools", "models", "projects", "terminals", "captureLevels"]) {
    assert.ok(source.includes(key), `缺筛选维度 ${key}`);
  }
});
