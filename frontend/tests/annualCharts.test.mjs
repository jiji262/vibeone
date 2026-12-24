import test from "node:test";
import assert from "node:assert/strict";
import { calendarParts, monthColumns, punchCard } from "../src/state/annualCharts.js";

const MONTHS = 12;
const HOURS = 24;
const day = (date, tokens) => ({ date, tokens });

function reviewOf(days, extra = {}) {
  const months = Array.from({ length: MONTHS }, (_, month) => ({
    month, tokens: days.filter((item) => Number(item.date.slice(5, 7)) - 1 === month).reduce((sum, item) => sum + item.tokens, 0),
  }));
  return { year: 2026, until: "2026-12-31", days, months, peak: days.reduce((best, item) => (best && best.tokens >= item.tokens ? best : item), null), ...extra };
}

test("每个月是一根由日子接成的横条:长度比最多的月份,每一格比当月", () => {
  const columns = monthColumns(reviewOf([day("2026-03-01", 30), day("2026-03-09", 10), day("2026-05-02", 80)]));
  assert.equal(columns.length, MONTHS);
  assert.deepEqual(columns.map((column) => column.height), [0, 0, 0.5, 0, 1, 0, 0, 0, 0, 0, 0, 0]);
  assert.deepEqual(columns[2].days.map((item) => [item.date, item.tokens, item.share]), [["2026-03-01", 30, 0.75], ["2026-03-09", 10, 0.25]]);
  assert.equal(columns[4].days[0].level, 1, "深浅比全年最忙的那天");
});

test("日历从周一排起,一年里每天一格,没用的日子深浅为零", () => {
  const [grid, ...others] = calendarParts(reviewOf([day("2026-01-01", 25), day("2026-03-01", 100)]), false);
  assert.equal(others.length, 0);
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
  assert.equal(calendarParts(reviewOf([day("2028-02-29", 1)], { year: 2028, until: "2028-12-31" }), false)[0].cells.length, 366);
  const [partial] = calendarParts(reviewOf([day("2026-01-02", 1)], { until: "2026-02-03" }), false);
  assert.equal(partial.cells.length, 34);
  assert.equal(partial.cells[33].date, "2026-02-03");
  assert.equal(partial.months.length, 2, "还没到的月份不标名字");
});

test("日历拆成上下半年:合起来还是一整年,两块的列数相同;下半年还没到就只有一块", () => {
  const [first, second] = calendarParts(reviewOf([day("2026-06-30", 25), day("2026-07-01", 100)]), true);
  assert.deepEqual([first.cells.length, second.cells.length], [181, 184]);
  assert.deepEqual([first.cells[180].level, second.cells[0].level], [0.5, 1]);
  assert.equal(second.offset, 2, "2026-07-01 是周三");
  assert.deepEqual([first.months.map((item) => item.month), second.months.map((item) => item.month)], [[0, 1, 2, 3, 4, 5], [6, 7, 8, 9, 10, 11]]);
  assert.equal(second.months[0].week, 0);
  for (let year = 2020; year < 2048; year += 1) {
    const parts = calendarParts(reviewOf([day(`${year}-01-01`, 1)], { year, until: `${year}-12-31` }), true);
    assert.equal(parts[0].weeks, parts[1].weeks, `${year} 年上下两块的格子要一样大`);
    for (const { cells, offset, weeks } of parts) assert.ok(cells.length + offset <= weeks * 7, `${year} 年放得下`);
  }
  assert.equal(calendarParts(reviewOf([day("2026-01-02", 1)], { until: "2026-06-30" }), true).length, 1);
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
