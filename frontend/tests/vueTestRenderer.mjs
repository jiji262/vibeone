import { registerHooks } from "node:module";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { createRenderer } from "vue";
import { compileScript, parse } from "vue/compiler-sfc";

// 仓库没有 jsdom:这里用最小的内存渲染器挂载组件、读文本、点按钮,
// 并把 .vue 即时编译成 ESM(不经 Vite 与 i18n 插件,文案保持中文源串)。
registerHooks({
  load(url, context, nextLoad) {
    if (!url.endsWith(".vue")) {
      return nextLoad(url, context);
    }
    const filename = fileURLToPath(url);
    const { descriptor } = parse(readFileSync(filename, "utf8"), { filename });
    const { content } = compileScript(descriptor, { id: filename, inlineTemplate: true });
    return { format: "module", source: content, shortCircuit: true };
  },
});

function createNode(type, text = "") {
  return { type, text, props: {}, children: [], parent: null };
}

function remove(child) {
  const siblings = child.parent?.children;
  if (siblings) siblings.splice(siblings.indexOf(child), 1);
  child.parent = null;
}

function insert(child, parent, anchor) {
  if (child.parent) remove(child);
  const index = anchor ? parent.children.indexOf(anchor) : -1;
  if (index >= 0) parent.children.splice(index, 0, child);
  else parent.children.push(child);
  child.parent = parent;
}

const renderer = createRenderer({
  createElement: (type) => createNode(type),
  createText: (text) => createNode("#text", text),
  createComment: (text) => createNode("#comment", text),
  setText: (node, text) => {
    node.text = text;
  },
  setElementText: (node, text) => {
    node.children = [];
    if (text) insert(createNode("#text", text), node, null);
  },
  insert,
  remove,
  parentNode: (node) => node.parent,
  nextSibling: (node) => {
    const siblings = node.parent?.children ?? [];
    return siblings[siblings.indexOf(node) + 1] ?? null;
  },
  patchProp: (node, key, _previous, next) => {
    node.props[key] = next;
  },
});

// mountTest 挂载组件;configure(app) 在挂载前执行(provide、errorHandler 等)。
export function mountTest(component, configure = () => {}) {
  const root = createNode("#root");
  const app = renderer.createApp(component);
  configure(app);
  app.mount(root);
  return { app, root };
}

export function textOf(node) {
  if (node.type === "#text") return node.text;
  if (node.type === "#comment") return "";
  return node.children.map(textOf).join("");
}

// elementTree 只留元素与非空文本:Fragment 的空锚点与注释不算界面结构。
export function elementTree(node) {
  return node.children
    .filter((child) => child.type !== "#comment" && !(child.type === "#text" && child.text === ""))
    .map((child) => (child.type === "#text" ? child.text : { [child.type]: elementTree(child) }));
}

export function findByText(node, text) {
  if (node.type !== "#text" && node.type !== "#comment" && textOf(node).trim() === text && node.type !== "#root") {
    const inner = node.children.map((child) => findByText(child, text)).find(Boolean);
    return inner ?? node;
  }
  return node.children.map((child) => findByText(child, text)).find(Boolean) ?? null;
}
