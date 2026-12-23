import test from "node:test";
import assert from "node:assert/strict";
import { calendarGrid, monthColumns, punchCard } from "../src/state/annualCharts.js";

const MONTHS = 12;
const HOURS = 24;
const day = (date, tokens) => ({ date, tokens });

function reviewOf(days, extra = {}) {
  const months = Array.from({ length: MONTHS }, (_, month) => ({
    month, tokens: days.filter((item) => Number(item.date.slice(5, 7)) - 1 === month).reduce((sum, item) => sum + item.tokens, 0),
  }));
  return { year: 2026, until: "2026-12-31", days, months, peak: days.reduce((best, item) => (best && best.tokens >= item.tokens ? best : item), null), ...extra };
}

test("每个月是一根由日子摞成的柱子:高度比最多的月份,每一格比当月", () => {
  const columns = monthColumns(reviewOf([day("2026-03-01", 30), day("2026-03-09", 10), day("2026-05-02", 80)]));
  assert.equal(columns.length, MONTHS);
  assert.deepEqual(columns.map((column) => column.height), [0, 0, 0.5, 0, 1, 0, 0, 0, 0, 0, 0, 0]);
  assert.deepEqual(columns[2].days.map((item) => [item.date, item.tokens, item.share]), [["2026-03-01", 30, 0.75], ["2026-03-09", 10, 0.25]]);
  assert.equal(columns[4].days[0].level, 1, "深浅比全年最忙的那天");
});

test("日历从周一排起,一年里每天一格,没用的日子深浅为零", () => {
  const grid = calendarGrid(reviewOf([day("2026-01-01", 25), day("2026-03-01", 100)]));
  assert.equal(grid.offset, 3, "2026-01-01 是周四");
  assert.equal(grid.weeks, 53);
  assert.equal(grid.cells.length, 365);
  assert.deepEqual(grid.cells[0], { date: "2026-01-01", day: day("2026-01-01", 25), level: 0.5 });
  assert.deepEqual([grid.cells[1].level, grid.cells[1].day], [0, null]);
  assert.equal(grid.cells[59].date, "2026-03-01");
  assert.equal(grid.cells[59].level, 1);
  assert.deepEqual(grid.months.slice(0, 3), [{ month: 0, week: 0 }, { month: 1, week: 4 }, { month: 2, week: 8 }]);
});

test("日历:闰年 366 天;今年还没到的日子不画", () => {
  assert.equal(calendarGrid(reviewOf([day("2028-02-29", 1)], { year: 2028, until: "2028-12-31" })).cells.length, 366);
  const partial = calendarGrid(reviewOf([day("2026-01-02", 1)], { until: "2026-02-03" }));
  assert.equal(partial.cells.length, 34);
  assert.equal(partial.cells[33].date, "2026-02-03");
  assert.equal(partial.months.length, 2, "还没到的月份不标名字");
});

test("时段图:圆的直径按平方根,面积才与用量成正比;同时给出最集中的钟点与星期", () => {
  const hours = Array.from({ length: 7 }, () => Array(HOURS).fill(0));
  hours[1][15] = 100;
  hours[4][15] = 25;
  hours[4][9] = 90;
  const card = punchCard(hours);
  assert.equal(card.rows[1][15].size, 1);
  assert.equal(card.rows[4][15].size, 0.5);
  assert.equal(card.rows[0][0].size, 0);
  assert.equal(card.rows[4][9].tokens, 90);
  assert.deepEqual([card.busiestHour, card.busiestWeekday], [15, 4]);
});
