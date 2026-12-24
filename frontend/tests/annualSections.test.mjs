import test from "node:test";
import assert from "node:assert/strict";
import { paginate, reportSections } from "../src/state/annualSections.js";

const LIMITS = { room: 1000, gap: 30, most: 50 };
const review = ({ months = 1, days = 1, hours = null }) => ({
  months: Array.from({ length: 12 }, (_, month) => ({ month, tokens: month < months ? 5 : 0 })),
  days: Array.from({ length: days }, (_, index) => ({ date: `2026-01-${index + 1}` })), hours,
});

test("记录太少时,不写看不出名堂的图", () => {
  assert.deepEqual(reportSections(review({})), ["lead", "tools", "models", "parts", "notes"]);
  assert.deepEqual(reportSections(review({ days: 6, hours: [[1]] })), ["lead", "calendar", "tools", "models", "parts", "notes"]);
  assert.deepEqual(reportSections(review({ days: 7, hours: [[1]] })), ["lead", "calendar", "hours", "tools", "models", "parts", "notes"]);
  assert.deepEqual(reportSections(review({ months: 2, days: 40, hours: [[1]] })).slice(0, 4), ["lead", "months", "calendar", "hours"]);
});

test("一节不拆到两页,顺序不变,一节都不丢", () => {
  const heights = [60, 400, 190, 240, 220, 420, 180, 160];
  const pages = paginate(heights, LIMITS);
  assert.deepEqual(pages.flatMap((page) => page.items), heights.map((_, index) => index));
  for (const { items, gap } of pages) {
    const total = items.reduce((sum, index) => sum + heights[index], 0) + gap * (items.length - 1);
    assert.ok(total <= LIMITS.room, `一页放了 ${total}`);
  }
});

test("正好放满时不多开一页,差一点就换页", () => {
  assert.equal(paginate([485, 485], LIMITS).length, 1);
  assert.equal(paginate([485, 486], LIMITS).length, 2);
});

test("剩下的高度匀到节与节之间,但不拉得太开", () => {
  assert.equal(paginate([300, 300, 320], LIMITS)[0].gap, 40);
  assert.equal(paginate([100, 100], LIMITS)[0].gap, LIMITS.most);
  assert.equal(paginate([100], LIMITS)[0].gap, LIMITS.gap);
});

test("比一页还高的一节单独占一页,不会死循环,也不影响后面", () => {
  assert.deepEqual(paginate([1200, 100], LIMITS).map((page) => page.items), [[0], [1]]);
  assert.deepEqual(paginate([], LIMITS), []);
});
