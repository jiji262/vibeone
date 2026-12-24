import test from "node:test";
import assert from "node:assert/strict";
import { paintSheet, repoLinks } from "../src/utils/annualPaint.js";

// 只够画报告用的假页面:每个节点自带位置和算好的样式,画布把调用记下来。
const CLEAR = "rgba(0, 0, 0, 0)";
const PLAIN = { display: "block", visibility: "visible", backgroundColor: CLEAR, color: "rgb(1, 2, 3)", fontWeight: "400", fontSize: "10px", fontFamily: "Test" };
for (const edge of ["Top", "Right", "Bottom", "Left"]) Object.assign(PLAIN, { [`border${edge}Width`]: "0px", [`border${edge}Color`]: "rgb(1, 2, 3)" });
for (const corner of ["TopLeft", "TopRight", "BottomRight", "BottomLeft"]) PLAIN[`border${corner}Radius`] = "0px";

const rect = (left, top, width, height) => ({ left, top, width, height });
const element = (box, style = {}, childNodes = [], extra = {}) => ({
  nodeType: 1, tagName: "DIV", childNodes, computed: { ...PLAIN, ...style }, getBoundingClientRect: () => box, ...extra,
});
// rects 是每个字的位置;一个字有几个位置时写成数组。
const text = (data, rects) => ({ nodeType: 3, data, rects });

function recorder() {
  const calls = [];
  const state = {};
  const context = new Proxy(state, {
    get: (target, name) => {
      if (name === "measureText") return () => ({ fontBoundingBoxAscent: 8, fontBoundingBoxDescent: 2 });
      return name in target ? target[name] : (...args) => { calls.push([name, ...args, ...(name.startsWith("fill") ? [state.fillStyle] : [])]); };
    },
  });
  return { calls, canvas: { getContext: () => context } };
}

let drawing;
globalThis.Node = { TEXT_NODE: 3, ELEMENT_NODE: 1 };
globalThis.getComputedStyle = (node) => node.computed;
globalThis.Path2D = class { constructor(d) { this.d = d; } };
globalThis.document = {
  createElement: () => { drawing = recorder(); return drawing.canvas; },
  createRange: () => {
    let from = null;
    return { setStart: (node, at) => { from = [node, at]; }, setEnd() {}, getClientRects: () => [from[0].rects[from[1]]].flat() };
  },
};

function paint(children, { scale = 2, style = {} } = {}) {
  const canvas = paintSheet(element(rect(100, 50, 540, 300.25), { backgroundColor: "rgb(9, 9, 9)", ...style }, children), scale);
  return { canvas, calls: drawing.calls, only: (name) => drawing.calls.filter(([call]) => call === name) };
}

test("画布是页面大小的 scale 倍,先整张铺满底色,取整多出来的一行也不透明", () => {
  const { canvas, calls } = paint([]);
  assert.deepEqual([canvas.width, canvas.height], [1080, 601]);
  assert.deepEqual(calls.slice(0, 2), [["fillRect", 0, 0, 1080, 601, "rgb(9, 9, 9)"], ["scale", 2, 2]]);
});

test("逐字画在浏览器排好的位置上,基线由字体的上下高度算出;空白和不占宽度的字不画", () => {
  const { only } = paint([element(rect(0, 0, 0, 0), {}, [text("字 A\u200b", [rect(110, 60, 10, 20), rect(120, 60, 3, 20), rect(123, 60, 6, 20), rect(129, 60, 0, 20)])])]);
  assert.deepEqual(only("fillText"), [["fillText", "字", 10, 23, "rgb(1, 2, 3)"], ["fillText", "A", 23, 23, "rgb(1, 2, 3)"]]);
});

test("换到新一行的第一个字画在新行开头,不留在上一行末尾", () => {
  const { only } = paint([element(rect(0, 0, 0, 0), {}, [text("甲乙", [rect(600, 60, 10, 20), [rect(610, 60, 0, 20), rect(100, 80, 10, 20)]])])]);
  assert.deepEqual(only("fillText").map(([, glyph, x, y]) => [glyph, x, y]), [["甲", 500, 23], ["乙", 0, 43]]);
});

test("四条边框各在各的边上,透明的不画;百分比圆角按边长算", () => {
  const box = rect(110, 60, 40, 20);
  const { only } = paint([
    element(box, { borderTopWidth: "1px", borderRightWidth: "2px", borderBottomWidth: "1px", borderLeftWidth: "3px", borderTopColor: CLEAR }),
    element(rect(100, 50, 20, 20), { backgroundColor: "rgb(5, 5, 5)", borderTopLeftRadius: "25%", borderTopRightRadius: "4px", borderBottomRightRadius: "99px" }),
  ]);
  const color = "rgb(1, 2, 3)";
  assert.deepEqual(only("fillRect").slice(1), [["fillRect", 48, 10, 2, 20, color], ["fillRect", 10, 29, 40, 1, color], ["fillRect", 10, 10, 3, 20, color]]);
  assert.deepEqual(only("arcTo").slice(-4).map((call) => call.at(-1)), [4, 10, 0, 5], "右上、右下、左下、左上;再大也不超过半边");
});

test("半透明的底色照画,完全透明的不画", () => {
  const painted = (backgroundColor) => paint([element(rect(100, 50, 9, 9), { backgroundColor })]).only("fill").length - 1;
  assert.deepEqual(["rgba(1, 2, 3, 0.5)", "rgb(1 2 3 / 0.55)", CLEAR, "rgb(1 2 3 / 0)", "transparent", "rgb(10, 20, 0)"].map(painted), [1, 1, 0, 0, 0, 1]);
});

test("页面上缩小显示的画布,存下来用原尺寸那张,位置对到整像素", () => {
  const original = { name: "原尺寸" };
  const { only } = paint([element(rect(100.3, 82.2, 540, 100), {}, [], { tagName: "CANVAS", original })]);
  assert.deepEqual(only("drawImage"), [["drawImage", original, 0.5, 32, 540, 100]]);
  const plain = element(rect(100, 50, 5, 5), {}, [], { tagName: "CANVAS" });
  assert.equal(paint([plain]).only("drawImage")[0][1], plain);
});

test("svg 按 viewBox 换算后画每条路径", () => {
  const path = { computed: { fill: "rgb(7, 7, 7)" }, getAttribute: () => "M0 0h1" };
  const { calls } = paint([element(rect(110, 60, 74, 74), {}, [], {
    tagName: "svg", viewBox: { baseVal: { x: -4, y: -4, width: 37, height: 37 } }, querySelectorAll: () => [path],
  })]);
  const drawn = calls.slice(calls.findIndex(([name]) => name === "save"));
  assert.deepEqual(drawn, [["save"], ["translate", 10, 10], ["scale", 2, 2], ["translate", 4, 4], ["fill", new Path2D("M0 0h1"), "rgb(7, 7, 7)"], ["restore"]]);
});

test("没显示的东西不进成品", () => {
  const hidden = (style) => element(rect(0, 0, 9, 9), style, [text("藏", [rect(1, 1, 9, 9)])]);
  assert.deepEqual(paint([hidden({ display: "none" }), hidden({ visibility: "hidden" })]).only("fillText"), []);
});

test("能点开仓库的区域按占整页的比例给出", () => {
  const sheet = { ...element(rect(100, 50, 800, 1000)), querySelectorAll: () => [element(rect(500, 950, 200, 50))] };
  assert.deepEqual(repoLinks(sheet), [{ left: 0.5, top: 0.9, width: 0.25, height: 0.05 }]);
});
