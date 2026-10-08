import { registerHooks } from "node:module";

// appState.js 经 Vite 别名引入依赖,Node 下需把别名映射回真实目录(与 vite.config.js 的 resolve.alias 一致)。
// 别名钩子必须先于 appState.js 的解析注册:测试文件先 import 本模块,再动态 import appState.js。
const VITE_ALIASES = [
  ["@/", new URL("../src/", import.meta.url)],
  ["@bindings/", new URL("../bindings/", import.meta.url)],
];

registerHooks({
  resolve(specifier, context, nextResolve) {
    const alias = VITE_ALIASES.find(([prefix]) => specifier.startsWith(prefix));
    if (!alias) {
      return nextResolve(specifier, context);
    }
    const target = new URL(specifier.slice(alias[0].length), alias[1]).href;
    // .vue 由 vueTestRenderer.mjs 的 load 钩子即时编译,不补 .js。
    return nextResolve(/\.(?:js|vue)$/.test(target) ? target : `${target}.js`, context);
  },
});
