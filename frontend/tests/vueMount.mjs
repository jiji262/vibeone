import { registerHooks } from "node:module";
import { existsSync, readFileSync, statSync } from "node:fs";
import { fileURLToPath, pathToFileURL } from "node:url";
import { createRenderer } from "vue";
import { compileScript, parse } from "vue/compiler-sfc";

// 在 Node 里挂载 .vue 组件做行为测试，不装 jsdom：
// load 钩子把 SFC 编成 ESM（inlineTemplate），自定义渲染器的节点是普通对象，
// 事件处理器原样留在节点 props 里，测试直接调用 onClick。任何 Vue 警告都当失败。
// 用法：测试文件先 import "./wailsSetup.mjs" 与本模块，再动态 import 组件与 appState（钩子要先于解析注册）。
// 本模块自带 @/ 与 @bindings/ 别名，不要再叠 viteAliases.mjs（它只认 .js）。

const SRC_ALIASES = [
  ["@/", fileURLToPath(new URL("../src/", import.meta.url))],
  ["@bindings/", fileURLToPath(new URL("../bindings/", import.meta.url))],
];
const IMPLICIT_SUFFIXES = [".js", ".vue", "/index.js"];

function isFile(path) {
  return existsSync(path) && statSync(path).isFile();
}

// 与 Vite 一样补全省略的扩展名；找不到就原样交给 Node 报错。
function withSuffix(path) {
  if (isFile(path)) return path;
  return IMPLICIT_SUFFIXES.map((suffix) => path + suffix).find(isFile) || path;
}

const RAW_QUERY = "?raw";

registerHooks({
  resolve(specifier, context, nextResolve) {
    // Vite 的 ?raw 导入:保留查询串,由 load 钩子把文件原文导出成字符串。
    if (specifier.endsWith(RAW_QUERY) && specifier.startsWith(".") && context.parentURL) {
      return { url: new URL(specifier, context.parentURL).href, shortCircuit: true };
    }
    const alias = SRC_ALIASES.find(([prefix]) => specifier.startsWith(prefix));
    if (alias) {
      const target = withSuffix(alias[1] + specifier.slice(alias[0].length));
      return nextResolve(pathToFileURL(target).href, context);
    }
    if (specifier.startsWith(".") && context.parentURL?.endsWith(".vue")) {
      const target = withSuffix(fileURLToPath(new URL(specifier, context.parentURL)));
      return nextResolve(pathToFileURL(target).href, context);
    }
    return nextResolve(specifier, context);
  },
  load(url, context, nextLoad) {
    if (new URL(url).search === RAW_QUERY) {
      const text = readFileSync(fileURLToPath(new URL(url).href.split("?")[0]), "utf8");
      return { format: "module", source: `export default ${JSON.stringify(text)};`, shortCircuit: true };
    }
    if (!url.endsWith(".vue")) return nextLoad(url, context);
    const filename = fileURLToPath(url);
    const { descriptor } = parse(readFileSync(filename, "utf8"), { filename });
    const { content } = compileScript(descriptor, { id: filename, inlineTemplate: true });
    return { format: "module", source: content, shortCircuit: true };
  },
});

function createNode(tag, text = "") {
  // v-model 等指令会给元素挂监听，补空实现即可。
  return { tag, text, props: {}, children: [], parent: null, addEventListener() {}, removeEventListener() {} };
}

function detach(node) {
  if (!node.parent) return;
  node.parent.children.splice(node.parent.children.indexOf(node), 1);
  node.parent = null;
}

// Teleport（Select 的下拉层、Drawer 等）的目标：一个游离节点，内容不进 root，textOf(root) 看不到它。
const teleportTarget = createNode("body");

const { createApp } = createRenderer({
  createElement: (tag) => createNode(tag),
  createText: (text) => createNode("#text", text),
  createComment: (text) => createNode("#comment", text),
  setText: (node, text) => { node.text = text; },
  setElementText: (node, text) => {
    node.children = text ? [{ ...createNode("#text", text), parent: node }] : [];
  },
  insert: (child, parent, anchor) => {
    detach(child);
    const at = anchor ? parent.children.indexOf(anchor) : -1;
    if (at >= 0) parent.children.splice(at, 0, child);
    else parent.children.push(child);
    child.parent = parent;
  },
  remove: detach,
  parentNode: (node) => node.parent,
  nextSibling: (node) => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null,
  patchProp: (node, key, _previous, next) => { node.props[key] = next; },
  querySelector: () => teleportTarget,
});

// 警告先收集、在 unmount 时统一抛出：warnHandler 里直接抛错会让 Vue 的 warn 跳过收尾，
// 之后整个进程的警告都被吞掉、依赖追踪也停在暂停状态。所以每个测试结尾都要调用 unmount。
export function mount(component, props = {}) {
  const root = createNode("root");
  const warnings = [];
  const app = createApp(component, props);
  app.config.warnHandler = (message) => { warnings.push(message); };
  app.mount(root);
  const unmount = () => {
    app.unmount();
    if (warnings.length) throw new Error(`Vue 警告：${warnings.join("\n")}`);
  };
  return { root, unmount };
}

// textOf 拼出节点下全部文字并压缩空白，便于按用户看到的文案断言。
export function textOf(node) {
  if (node.tag === "#text") return node.text;
  if (node.tag === "#comment") return "";
  return node.children.map(textOf).join("").replace(/\s+/g, " ");
}

function findAll(node, predicate, found = []) {
  if (predicate(node)) found.push(node);
  for (const child of node.children) findAll(child, predicate, found);
  return found;
}

export function buttonsByText(root, label) {
  return findAll(root, (node) => node.tag === "button" && textOf(node).trim() === label);
}

export function clickButton(root, label) {
  const hits = buttonsByText(root, label);
  if (hits.length !== 1) throw new Error(`按钮「${label}」找到 ${hits.length} 个`);
  hits[0].props.onClick();
}
