import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import "./wailsSetup.mjs";
import "./viteAliases.mjs";
import { elementTree, findByText, mountTest, textOf } from "./vueTestRenderer.mjs";

// 别名与 .vue 编译钩子必须先于组件解析注册,所以用动态 import。
const { defineComponent, h, nextTick, reactive, ref, watch } = await import("vue");
const { routeLocationKey } = await import("vue-router");
const { isRenderPhaseError } = await import("../src/composables/useErrorBoundary.js");
const { default: ErrorBoundary } = await import("../src/components/ui/ErrorBoundary.vue");

const FALLBACK_TITLE = "这一页出错了";
// Vue ErrorCodes:开发构建给可读名,生产构建给错误码链接;断言统一比错误码,两种构建下都能跑。
const DEV_INFO_CODES = { "setup function": 0, "render function": 1, "watcher callback": 3, "component event handler": 6 };

function infoCode(info) {
  return DEV_INFO_CODES[info] ?? Number(String(info).match(/#runtime-(\d+)$/)?.[1]);
}

// 用真实的 ErrorBoundary.vue 包住 slot,路由用可变的假 route 注入;记录冒泡到 app.config.errorHandler 的错误。
function mountBoundary(renderPage, path = "/usage") {
  const route = reactive({ path, query: {} });
  const captured = [];
  const Host = defineComponent({ setup: () => () => h(ErrorBoundary, null, { default: () => renderPage(route) }) });
  const { root } = mountTest(Host, (app) => {
    app.provide(routeLocationKey, route);
    app.config.errorHandler = (error, _instance, info) => captured.push({ message: error.message, code: infoCode(info) });
    app.config.warnHandler = () => {};
  });
  return { root, route, captured };
}

const Page = defineComponent({
  props: { label: { type: String, default: "page" } },
  setup: (props) => () => h("section", [h("h1", props.label)]),
});

test("Vue 的 setup/render 错误码(开发与生产两种 info)才算渲染期错误", () => {
  for (const info of ["setup function", "render function", "https://vuejs.org/error-reference/#runtime-0", "https://vuejs.org/error-reference/#runtime-1"]) {
    assert.equal(isRenderPhaseError(info), true, info);
  }
  for (const info of ["component event handler", "native event handler", "watcher callback", "mounted hook", "https://vuejs.org/error-reference/#runtime-5", "https://vuejs.org/error-reference/#runtime-3", undefined]) {
    assert.equal(isRenderPhaseError(info), false, String(info));
  }
});

test("正常路径:边界不加任何元素,页面结构与不包边界时一致", () => {
  const bare = mountTest(defineComponent({ setup: () => () => h(Page, { label: "中继" }) }));
  const { root, captured } = mountBoundary(() => h(Page, { label: "中继" }));
  assert.deepEqual(elementTree(root), elementTree(bare.root));
  assert.deepEqual(captured, []);
});

test("页面 render 抛错:显示降级面板,错误照常冒泡给全局上报", async () => {
  const Broken = defineComponent({ render: () => { throw new Error("render boom"); } });
  const { root, captured } = mountBoundary(() => h(Broken));
  await nextTick();
  assert.match(textOf(root), new RegExp(FALLBACK_TITLE));
  assert.deepEqual(captured, [{ message: "render boom", code: 1 }]);
  assert.doesNotMatch(textOf(root), /render boom/, "不向用户显示错误原文与堆栈");
});

test("页面 setup 抛错:同样显示降级面板", async () => {
  const Broken = defineComponent({ setup: () => { throw new Error("setup boom"); } });
  const { root, captured } = mountBoundary(() => h(Broken));
  await nextTick();
  assert.match(textOf(root), new RegExp(FALLBACK_TITLE));
  assert.equal(captured[0]?.code, 0);
});

test("事件处理器与 watcher 出错只上报,不换页(不打断正在编辑的抽屉)", async () => {
  const source = ref(0);
  let emitSave;
  const Emitter = defineComponent({
    emits: ["save"],
    setup: (_props, { emit }) => {
      emitSave = () => emit("save");
      return () => h("button", "保存");
    },
  });
  const Editor = defineComponent({
    setup: () => {
      watch(source, () => { throw new Error("watch boom"); });
      return () => h("section", [h(Emitter, { onSave: () => { throw new Error("handler boom"); } })]);
    },
  });
  const { root, captured } = mountBoundary(() => h(Editor));
  emitSave();
  source.value += 1;
  await nextTick();
  await nextTick();
  assert.doesNotMatch(textOf(root), new RegExp(FALLBACK_TITLE));
  assert.match(textOf(root), /保存/);
  assert.deepEqual(captured.map(({ code }) => code), [6, 3]);
});

test("query 变化不重挂载页面;没出错时切换路径也不经边界重挂载", async () => {
  let setups = 0;
  const Counted = defineComponent({
    setup: () => {
      setups += 1;
      return () => h("section", "usage");
    },
  });
  const { route } = mountBoundary(() => h(Counted));
  route.query = { view: "records" };
  await nextTick();
  route.path = "/usage/next";
  await nextTick();
  assert.equal(setups, 1);
});

test("出错后切换路由路径自动复位,显示新页面", async () => {
  const Broken = defineComponent({ render: () => { throw new Error("render boom"); } });
  const { root, route } = mountBoundary((current) => (current.path === "/usage" ? h(Broken) : h(Page, { label: "中继" })));
  await nextTick();
  assert.match(textOf(root), new RegExp(FALLBACK_TITLE));
  route.path = "/relay";
  await nextTick();
  await nextTick();
  assert.equal(textOf(root), "中继");
});

test("出错后只改 query 不复位,仍显示降级面板", async () => {
  const Broken = defineComponent({ render: () => { throw new Error("render boom"); } });
  const { root, route } = mountBoundary(() => h(Broken));
  await nextTick();
  route.query = { view: "records" };
  await nextTick();
  assert.match(textOf(root), new RegExp(FALLBACK_TITLE));
});

test("重试按钮重新渲染当前页", async () => {
  let shouldThrow = true;
  const Flaky = defineComponent({
    render: () => {
      if (shouldThrow) throw new Error("render boom");
      return h("section", "恢复了");
    },
  });
  const { root } = mountBoundary(() => h(Flaky));
  await nextTick();
  shouldThrow = false;
  findByText(root, "重试").props.onClick();
  await nextTick();
  assert.equal(textOf(root), "恢复了");
});

test("MainLayout 用边界包住 router-view,两者都不带 key(key 会让 query 切换整页重挂载)", () => {
  const layout = readFileSync(new URL("../src/layouts/MainLayout.vue", import.meta.url), "utf8");
  assert.match(layout, /<ErrorBoundary>\s*<router-view \/>\s*<\/ErrorBoundary>/);
  assert.match(layout, /import ErrorBoundary from "@\/components\/ui\/ErrorBoundary\.vue";/);
  const boundary = readFileSync(new URL("../src/components/ui/ErrorBoundary.vue", import.meta.url), "utf8");
  assert.doesNotMatch(boundary, /fullPath|:key=|rounded-\[|shadow/);
  assert.match(boundary, /useErrorBoundary\(\(\) => route\.path\)/);
});
