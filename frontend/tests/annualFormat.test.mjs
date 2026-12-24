import test from "node:test";
import assert from "node:assert/strict";
import {
  compactParts, compactText, costText, dayText, joinSentences, keepClauses, monthNames, monthTitle, percentText, usageTip, weekdayNames, weekdayTitle,
} from "../src/state/annualFormat.js";

const cost = (dollars, pricedCalls = 1, totalCalls = 1) => ({ microUsd: Math.round(dollars * 1e6), pricedCalls, totalCalls });

test("大数按语言选单位:中日文用万、亿,英文用 K、M、B,俄文用自己的缩写", () => {
  assert.deepEqual(compactParts(123_456_789_012, "zh-CN"), ["1,235", "亿"]);
  assert.deepEqual(compactParts(3_456_789_012, "zh-CN"), ["34.6", "亿"]);
  assert.deepEqual(compactParts(12_000, "zh-CN"), ["1.2", "万"]);
  assert.deepEqual(compactParts(123_456_789_012, "ja-JP"), ["1,235", "億"]);
  assert.deepEqual(compactParts(123_456_789_012, "en-US"), ["123.5", "B"]);
  assert.deepEqual(compactParts(2_000, "en-US"), ["2", "K"]);
  assert.deepEqual(compactParts(123_456_789_012, "ru-RU"), ["123,5", "млрд"]);
  assert.deepEqual(compactParts(1_200_000_000_000, "zh-CN"), ["1.2", "万亿"]);
});

test("四舍五入进位到下一个单位时,换成那个单位", () => {
  assert.deepEqual(compactParts(999_950, "en-US"), ["1", "M"]);
  assert.deepEqual(compactParts(999_949, "en-US"), ["999.9", "K"]);
  assert.deepEqual(compactParts(999_950_000, "ru-RU"), ["1", "млрд"]);
  assert.deepEqual(compactParts(99_995_000, "zh-CN"), ["1", "亿"]);
  assert.deepEqual(compactParts(99_994_999, "zh-CN"), ["9,999", "万"]);
  assert.deepEqual(compactParts(999_950_000_000, "ja-JP"), ["1", "兆"]);
  assert.deepEqual(compactParts(9_999, "zh-CN"), ["9,999", ""]);
});

test("不到一个单位时原样显示,没有单位也不留空格", () => {
  assert.deepEqual(compactParts(999, "zh-CN"), ["999", ""]);
  assert.equal(compactText(0, "en-US"), "0");
  assert.equal(compactText(3_456_789_012, "zh-CN"), "34.6 亿");
  assert.equal(compactText(3_456_789_012, "en-US"), "3.5B");
});

test("金额:有没定价的调用就向下取整并带加号,全部定价时四舍五入", () => {
  assert.equal(costText(cost(23_456.99, 9, 10)), "$23,456+");
  assert.equal(costText(cost(23_456.99, 10, 10)), "$23,457");
  assert.equal(costText(cost(38.609, 1, 2)), "$38.60+");
  assert.equal(costText(cost(38.609)), "$38.61");
  assert.equal(costText(cost(0.004)), "<$0.01");
});

test("向下取整按整数微美元算:整分的金额不会因为浮点误差少一分", () => {
  const wrong = [];
  for (let cents = 1; cents < 10_000; cents += 1) {
    const text = costText({ microUsd: cents * 10_000, pricedCalls: 1, totalCalls: 2 });
    if (text !== "$" + (cents / 100).toFixed(2) + "+") wrong.push(text);
  }
  assert.deepEqual(wrong, []);
});

test("没有任何可计费用量时金额是空串,由界面决定不显示", () => {
  assert.equal(costText(cost(0, 0, 5)), "");
  assert.equal(costText(cost(0)), "");
});

test("占比不把接近零说成零,也不把接近全部说成全部", () => {
  assert.equal(percentText(957, 1000, "zh-CN"), "95.7%");
  assert.equal(percentText(1, 4, "zh-CN"), "25%");
  assert.equal(percentText(1, 10_000, "zh-CN"), "<0.1%");
  assert.equal(percentText(9_999, 10_000, "zh-CN"), "99.9%");
  assert.equal(percentText(5, 5, "zh-CN"), "100%");
  assert.equal(percentText(0, 0, "zh-CN"), "0%");
  assert.equal(percentText(957, 1000, "ru-RU"), "95,7\u00a0%", "小数点跟着界面语言");
});

test("日期只看年月日,不受本机时区影响", () => {
  assert.equal(dayText("2026-11-09", "zh-CN"), "11月9日");
  assert.equal(dayText("2026-01-01", "en-US"), "January 1");
  assert.deepEqual(monthNames("zh-CN").slice(0, 2), ["1月", "2月"]);
  assert.equal(monthNames("en-US")[11], "Dec");
  assert.deepEqual([weekdayNames("zh-CN")[0], weekdayNames("zh-CN")[6]], ["周一", "周日"]);
});

test("句子里的月份、星期用全称,中文用短写", () => {
  assert.deepEqual([monthTitle(9, "zh-CN"), weekdayTitle(1, "zh-CN")], ["10月", "周二"]);
  assert.deepEqual([monthTitle(9, "en-US"), weekdayTitle(1, "en-US")], ["October", "Tuesday"]);
  assert.deepEqual([monthTitle(9, "ru-RU"), weekdayTitle(1, "ru-RU")], ["октябрь", "вторник"]);
});

test("中文、日文的标题只在标点后换行,数字和量词不拆开;别的语言原样", () => {
  assert.equal(keepClauses("有 3 天在用，共 9 次。", "zh-CN"), "有\u00a03\u00a0天在用，\u200b共\u00a09\u00a0次。\u200b");
  assert.equal(keepClauses("使った日は 3 日、計 9 回", "ja-JP"), "使った日は\u00a03\u00a0日、\u200b計\u00a09\u00a0回");
  assert.equal(keepClauses("3 active days, 9 calls", "en-US"), "3 active days, 9 calls");
  assert.equal(typeof keepClauses({ toString: () => "甲 乙" }, "zh-CN"), "string", "打包后的译文对象也要转成普通字符串");
});

test("悬停文字一行一项,关掉费用或没有费用时少一行", () => {
  const usage = { tokens: 3_456_789_012, cost: cost(1_234) };
  assert.equal(usageTip("11月9日", usage, { locale: "zh-CN", showCost: true }), "11月9日\n34.6 亿 token\n$1,234");
  assert.equal(usageTip("11月9日", usage, { locale: "zh-CN", showCost: false }), "11月9日\n34.6 亿 token");
  assert.equal(usageTip("15:00", { tokens: 5 }, { locale: "en-US", showCost: true }), "15:00\n5 tokens");
});

test("几句话连成一段:中日文不留空格,其余语言留一个;空的跳过", () => {
  assert.equal(joinSentences(["甲。", "", false, "乙。"], "zh-CN"), "甲。乙。");
  assert.equal(joinSentences(["甲。", "乙。"], "ja-JP"), "甲。乙。");
  assert.equal(joinSentences(["One.", undefined, "Two."], "en-US"), "One. Two.");
});
