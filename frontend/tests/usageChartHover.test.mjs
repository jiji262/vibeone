import test from "node:test";
import assert from "node:assert/strict";
import {
  DONUT_CIRCUMFERENCE,
  donutArcs,
  donutCenter,
  tipSideClass,
  tipVerticalClass,
} from "../src/state/usageChartHover.js";

function dashLength(arc) {
  return Number(arc.dashArray.split(" ")[0]);
}

test("环形扇区弧长按占比切分,首尾拼满整圈", () => {
  const arcs = donutArcs([{ key: "a", value: 60 }, { key: "b", value: 30 }, { key: "c", value: 10 }]);
  assert.equal(arcs.length, 3);
  const drawn = arcs.reduce((sum, arc) => sum + dashLength(arc), 0);
  assert.ok(Math.abs(drawn - DONUT_CIRCUMFERENCE) < 0.01, `drawn=${drawn}`);
  assert.ok(Math.abs(dashLength(arcs[0]) - DONUT_CIRCUMFERENCE * 0.6) < 0.01);
});

test("环形扇区起点依次后移,dashoffset 单调递减且首段为 0", () => {
  const arcs = donutArcs([{ key: "a", value: 1 }, { key: "b", value: 1 }, { key: "c", value: 2 }]);
  assert.equal(arcs[0].dashOffset, 0);
  assert.ok(arcs[1].dashOffset < arcs[0].dashOffset);
  assert.ok(arcs[2].dashOffset < arcs[1].dashOffset);
  // 第三段起点 = 前两段占比之和(50%)
  assert.ok(Math.abs(arcs[2].dashOffset + DONUT_CIRCUMFERENCE * 0.5) < 0.01, `offset=${arcs[2].dashOffset}`);
});

test("环形扇区保留原字段,空输入与全零输入不抛错", () => {
  const arcs = donutArcs([{ key: "只有一项", value: 5, color: "rgb(1 2 3)" }]);
  assert.equal(arcs[0].key, "只有一项");
  assert.equal(arcs[0].color, "rgb(1 2 3)");
  assert.deepEqual(donutArcs(null), []);
  const zero = donutArcs([{ key: "a", value: 0 }]);
  assert.equal(dashLength(zero[0]), 0);
  assert.equal(zero[0].dashOffset, 0);
});

test("中心区未命中扇区时显示总量,命中时换成该项名称/数值/占比", () => {
  const segments = [{ key: "claude-code", valueText: "1.2M", shareText: "62.0%" }];
  const idle = donutCenter(segments, -1, { caption: "Tokens", value: "2M" });
  assert.deepEqual(idle, { caption: "Tokens", value: "2M", share: "", active: false });
  const hit = donutCenter(segments, 0, { caption: "Tokens", value: "2M" });
  assert.deepEqual(hit, { caption: "claude-code", value: "1.2M", share: "62.0%", active: true });
  // 越界下标按未命中处理,不能让浮层显示 undefined
  assert.equal(donutCenter(segments, 9, { caption: "Tokens", value: "2M" }).active, false);
});

test("浮层贴边:两端锚点靠边展开,中段居中", () => {
  assert.equal(tipSideClass(0, 24), "left-0");
  assert.equal(tipSideClass(23, 24), "right-0");
  assert.equal(tipSideClass(12, 24), "left-1/2 -translate-x-1/2");
  // 只有一根柱子时没有"边",直接居中
  assert.equal(tipSideClass(0, 1), "left-1/2 -translate-x-1/2");
});

test("浮层纵向:热力图前两行朝下,其余朝上", () => {
  assert.match(tipVerticalClass(0), /^top-full/);
  assert.match(tipVerticalClass(1), /^top-full/);
  assert.match(tipVerticalClass(2), /^bottom-full/);
  assert.match(tipVerticalClass(6), /^bottom-full/);
});
