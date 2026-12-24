import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";

const { copySheet } = await import("../src/composables/usePosterSheets.js");

// 记下每一步缩到多大。
function shrink(size, displayWidth, devicePixelRatio = 1) {
  const steps = [];
  const canvas = () => ({ getContext: () => ({ drawImage: (_, x, y, width, height) => { steps.push([width, height]); } }) });
  globalThis.document.createElement = canvas;
  globalThis.window.devicePixelRatio = devicePixelRatio;
  copySheet(canvas(), { width: size[0], height: size[1] }, displayWidth);
  return steps;
}

test("缩小时先缩掉零头,后面每次正好一半:这样密的圈不起摩尔纹", () => {
  assert.deepEqual(shrink([1985, 2647], 465), [[1860, 2480], [930, 1240], [465, 620]]);
  assert.deepEqual(shrink([1080, 1440], 440), [[880, 1173], [440, 587]]);
});

test("缩不到一半时一步到位;比原图大的屏幕也不放大", () => {
  assert.deepEqual(shrink([1985, 2647], 794, 2), [[1588, 2118]]);
  assert.deepEqual(shrink([1080, 1350], 540, 2), [[1080, 1350]]);
  assert.deepEqual(shrink([1080, 1350], 540, 3), [[1080, 1350]]);
});

test("宽度是 0 时也停得下来", () => {
  assert.deepEqual(shrink([1024, 1024], 0).at(-1), [1, 1]);
});
