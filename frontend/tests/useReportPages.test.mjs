import test from "node:test";
import assert from "node:assert/strict";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

const { nextTick, ref, shallowRef } = await import("vue");
const { useReportPages } = await import("../src/composables/useReportPages.js");
const { useSheetFit } = await import("../src/composables/useSheetFit.js");
globalThis.document.fonts = { load: async () => [] };
globalThis.requestAnimationFrame = (run) => { run(); };
const settle = () => new Promise((resolve) => { setTimeout(resolve, 5); });
const HEIGHTS = { lead: 400, months: 500, models: 300, notes: 200 };
const itemsOf = (pages) => pages.value.map((page) => page.items);

// 假页面照着当前的分页给出每一节的高度:真实页面里节就分散在各页里。
function setup({ sections = ["lead", "months", "models"], paged = true, heights = HEIGHTS } = {}) {
  const review = shallowRef({ sections });
  const measured = [];
  let result;
  const root = ref({
    querySelectorAll: () => {
      measured.push(itemsOf(result.pages));
      return result.pages.value.map(({ items }) => ({
        clientHeight: 1000, children: items.map((id) => ({ getBoundingClientRect: () => ({ height: heights[id] }) })),
      }));
    },
  });
  const { unmount } = mount({
    setup() {
      result = { pages: useReportPages(root, () => ({ sections: review.value.sections, paged }), { atFullSize: (work) => work(), watched: review }) };
      return () => null;
    },
  });
  return { ...result, review, heights, measured, unmount };
}

test("先全放一页,量出高度后按高度分页", async () => {
  const { pages, unmount } = setup();
  assert.deepEqual(itemsOf(pages), [["lead", "months", "models"]]);
  await settle();
  assert.deepEqual(itemsOf(pages), [["lead", "months"], ["models"]]);
  unmount();
});

test("扫描时重读,节没有变:页不合并也不重建,正在看的位置不会跳;高度变了才改分法", async () => {
  const { pages, review, heights, measured, unmount } = setup({ heights: { ...HEIGHTS } });
  await settle();
  const before = pages.value;
  measured.length = 0;
  review.value = { sections: ["lead", "months", "models"] };
  assert.equal(pages.value, before);
  await settle();
  assert.equal(pages.value, before);
  assert.deepEqual(measured, [[["lead", "months"], ["models"]]], "在分好的页里直接量");
  heights.months = 200;
  review.value = { sections: ["lead", "months", "models"] };
  await settle();
  assert.deepEqual(itemsOf(pages), [["lead", "months", "models"]]);
  unmount();
});

test("换了一份回顾、节不一样了:立刻回到一页,不拿旧的节去画新的数据;量完再分", async () => {
  const { pages, review, unmount } = setup();
  await settle();
  review.value = { sections: ["lead", "months", "notes", "models"] };
  assert.deepEqual(itemsOf(pages), [["lead", "months", "notes", "models"]]);
  await nextTick();
  await settle();
  assert.deepEqual(itemsOf(pages), [["lead", "months"], ["notes", "models"]]);
  unmount();
});

test("长图只有一页,不去量高度", async () => {
  const { pages, measured, unmount } = setup({ paged: false });
  await settle();
  assert.equal(pages.value.length, 1);
  assert.deepEqual(measured, []);
  unmount();
});

function setupFit(width = 794) {
  const parent = { name: "外框" };
  const style = {};
  const root = ref({ style, parentElement: parent });
  let notify;
  globalThis.ResizeObserver = class { constructor(run) { notify = run; } observe() {} disconnect() {} };
  let result;
  const { unmount } = mount({ setup() { result = useSheetFit(root, () => width); return () => null; } });
  const resize = (target, contentRect) => notify([{ target, contentRect }]);
  return { ...result, style, resizeFrame: (value) => resize(parent, { width: value }), resizeSheets: (height) => resize(root.value, { height }), unmount };
}

test("放不下时整体缩小,不用会改字号的 zoom;外框按缩小后的高度占位,放得下时不占位也不变形", () => {
  const { frame, sheets, resizeFrame, resizeSheets, unmount } = setupFit(800);
  assert.deepEqual([frame.value, sheets.value], [{}, { width: "800px" }]);
  resizeSheets(3000);
  resizeFrame(400);
  assert.deepEqual([frame.value, sheets.value], [{ height: "1500px" }, { width: "800px", transform: "scale(0.5)" }]);
  resizeFrame(0);
  assert.equal(sheets.value.transform, "scale(0.5)", "页面藏起来时宽度是 0,沿用原来的");
  resizeFrame(1200);
  assert.deepEqual([frame.value, sheets.value], [{}, { width: "800px" }]);
  unmount();
});

test("量高度、画成品时按原尺寸,做完或出错后都缩回去", () => {
  const { atFullSize, style, resizeFrame, unmount } = setupFit(800);
  resizeFrame(400);
  assert.equal(atFullSize(() => style.transform), "none");
  assert.equal(style.transform, "scale(0.5)");
  assert.throws(() => atFullSize(() => { throw new Error("画坏了"); }), /画坏了/);
  assert.equal(style.transform, "scale(0.5)");
  unmount();
});
