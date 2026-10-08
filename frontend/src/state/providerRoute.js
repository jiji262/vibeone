// 模型页渠道抽屉的路由约定：/models?edit=N 打开抽屉（-1 为新增）；
// 可选 type=openai|anthropic 只决定新增抽屉的默认协议，不改列表的协议筛选。
// 零依赖（不 import wails / appState / vue），可被 node --test 直接单测。
import { CLIENT_PROVIDER_TYPE } from "./clientBindings.js";

const DRAWER_PROVIDER_TYPES = new Set(["openai", "anthropic"]);

// providerCreateRoute 接管页「新增渠道」的跳转：Anthropic 协议的工具带上 type，其余保持原来的 /models?edit=-1。
export function providerCreateRoute(clientID) {
  const query = { edit: "-1" };
  if (CLIENT_PROVIDER_TYPE[clientID] === "anthropic") query.type = "anthropic";
  return { path: "/models", query };
}

// drawerTypeFromQuery 读 query.type，不认识的值一律当没传。
export function drawerTypeFromQuery(value) {
  const type = typeof value === "string" ? value : "";
  return DRAWER_PROVIDER_TYPES.has(type) ? type : "";
}
