import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { readFileSync, readdirSync } from "node:fs";
import { COST_STATES, costCardView, kpiCostFields, kpiCostState, scanCompletionMessage } from "../src/state/usageCostView.js";
import { localKpiRows } from "../src/state/usageLocalModel.js";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const SRC_DIR = new URL("../src/", import.meta.url);
const CHINESE_COMPARISON = /(?:===|!==|case)\s*["'`][^"'`\n]*[一-鿿]/;

function costRow(kpi, pricing) {
  return localKpiRows([{ key: "estimated_cost_micro_usd", ...kpi }], pricing)[0][0];
}

test("全部按内置价定价:精确值,无明细与说明", () => {
  const cost = costRow({ value: 1_234_000, known: true }, {
    knownCostMicroUsd: 1_234_000,
    priceCoverage: { pricedAttempts: 10, totalAttempts: 10, approximateAttempts: 0, approximateCostMicroUsd: 0 },
  });
  assert.equal(cost.costState, COST_STATES.exact);
  assert.equal(cost.value, "$1.23");
  assert.deepEqual(cost.details, []);
  assert.equal(cost.note, "");
});

test("全部已定价但含社区价:金额为精确+近似之和,明细写出近似部分,用费用色", () => {
  const cost = costRow({ value: 5_000_000, known: true }, {
    knownCostMicroUsd: 5_000_000,
    priceCoverage: { pricedAttempts: 10, totalAttempts: 10, approximateAttempts: 4, approximateCostMicroUsd: 1_250_000 },
  });
  assert.equal(cost.costState, COST_STATES.approximate);
  assert.equal(cost.value, "$5.00");
  assert.deepEqual(cost.details, ["其中 $1.25 按社区价估算"]);
  assert.equal(cost.detailTone, "text-cost-ink");
  assert.match(cost.note, /LiteLLM 社区价格表/);
  assert.doesNotMatch(cost.note, /下限/);
});

test("仍有未定价且含社区价:≥ 下限,明细先写近似再写未定价次数,用警示色", () => {
  const cost = costRow({ value: 0, known: false }, {
    knownCostMicroUsd: 4_630_000,
    priceCoverage: { pricedAttempts: 116, totalAttempts: 27_504, approximateAttempts: 40, approximateCostMicroUsd: 300_000 },
  });
  assert.equal(cost.costState, COST_STATES.partial);
  assert.equal(cost.value, "≥$4.63");
  assert.deepEqual(cost.details, ["其中 $0.30 按社区价估算", "未定价 27,388 次"]);
  assert.equal(cost.detailTone, "text-warn-ink");
  assert.match(cost.note, /下限/);
  assert.match(cost.note, /LiteLLM 社区价格表/);
});

test("仍有未定价、没有社区价:明细只写未定价次数,说明不提社区价", () => {
  const cost = costRow({ value: 0, known: false }, {
    knownCostMicroUsd: 16_931_440_000,
    priceCoverage: { pricedAttempts: 105_796, totalAttempts: 106_187 },
  });
  assert.deepEqual(cost.details, ["未定价 391 次"]);
  assert.match(cost.note, /完整费用的下限/);
  assert.doesNotMatch(cost.note, /LiteLLM/);
});

test("后端给的近似次数不是数字时按 0 处理,不凭空冒出近似明细", () => {
  const view = costCardView({ known: true }, { priceCoverage: { pricedAttempts: 3, totalAttempts: 3, approximateAttempts: "x" } });
  assert.equal(view.state, COST_STATES.exact);
  assert.deepEqual(view.details, []);
  assert.equal(costCardView(undefined, {}), null);
  assert.deepEqual(kpiCostFields(null), { costState: "", details: [], detailTone: "", note: "" });
});

test("非费用格不带费用字段", () => {
  const rows = localKpiRows([{ key: "tokens", value: 10, known: true }], {});
  const tokens = rows.flat().find((kpi) => kpi.key === "tokens");
  assert.deepEqual([tokens.costState, tokens.details, tokens.detailTone, tokens.note], ["", [], "", ""]);
});

test("完成横幅按状态码选文案:含近似时不说「精确值」", () => {
  const rows = (state) => [[{ key: "tokens" }, { key: "estimated_cost_micro_usd", costState: state }]];
  assert.equal(kpiCostState(rows(COST_STATES.approximate)), COST_STATES.approximate);
  assert.equal(kpiCostState([]), "");
  const exact = scanCompletionMessage(COST_STATES.exact);
  assert.match(exact, /精确值/);
  assert.doesNotMatch(scanCompletionMessage(COST_STATES.approximate), /精确值/);
  assert.match(scanCompletionMessage(COST_STATES.approximate), /社区价估算/);
  assert.match(scanCompletionMessage(COST_STATES.partial), /费用下限/);
  assert.match(scanCompletionMessage(COST_STATES.unpriced), /「—」/);
  assert.equal(scanCompletionMessage(""), exact);
  assert.equal(new Set(Object.values(COST_STATES).map(scanCompletionMessage)).size, 4);
});

// 后端在区间里一次调用都没有时也给 known=false(summarizeDashboardCost 要求 TotalAttempts>0 才算完整)。
// 只断言文案不声称「有模型没价格」,不钉具体措辞。
test("区间里没有任何调用时,完成横幅不说有模型还没有价格", () => {
  const completion = (priceCoverage) => scanCompletionMessage(kpiCostState(localKpiRows(
    [{ key: "estimated_cost_micro_usd", value: 0, known: false }],
    { knownCostMicroUsd: 0, priceCoverage },
  )));
  const empty = completion({ pricedAttempts: 0, totalAttempts: 0 });
  for (const state of [COST_STATES.unpriced, COST_STATES.partial]) {
    assert.notEqual(empty, scanCompletionMessage(state), state);
  }
  assert.doesNotMatch(empty, /未定价|还没有价格/);
  // 对照:真有调用却一次都没定价,仍是未定价文案。
  assert.equal(completion({ pricedAttempts: 0, totalAttempts: 12 }), scanCompletionMessage(COST_STATES.unpriced));
});

test("费用视图只按数值与状态码分支,不拿中文文案做比较", () => {
  for (const path of ["../src/state/usageCostView.js", "../src/state/usageLocalModel.js"]) {
    assert.doesNotMatch(read(path), CHINESE_COMPARISON, path);
  }
});

// 近似披露只在快照价口径成立:current 口径下后端不带价格来源,approximate* 恒为 0。
// 界面目前没有任何入口把 pricingMode 设成 current(只有 usageQuery.js 的白名单认这个值);
// 谁要加入口,这条会红,提醒先给 current 口径补上价格来源。
test("界面没有切到 current 计价口径的入口", () => {
  const files = readdirSync(SRC_DIR, { recursive: true })
    .filter((file) => /\.(?:js|vue)$/.test(file) && !file.startsWith("i18n"))
    .filter((file) => /["'`]current["'`]/.test(readFileSync(new URL(file, SRC_DIR), "utf8")));
  assert.deepEqual(files, ["state/usageQuery.js"]);
});

test("用量页按状态码选完成文案,明细逐段渲染,不再读已删除的 partial/detail 字段", () => {
  const source = read("../src/views/UsageLocal.vue");
  assert.match(source, /scanCompletionMessage\(kpiCostState\(kpiRows\.value\)\)/);
  assert.match(source, /v-for="\(part, index\) in kpi\.details"/);
  assert.match(source, /:class="kpi\.detailTone"/);
  assert.doesNotMatch(source, /kpi\.partial|kpi\.detail\b/);
  assert.doesNotMatch(source, /数字已是精确值/);
  assert.doesNotMatch(source, CHINESE_COMPARISON);
});
