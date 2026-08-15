// 界面层客户端清单:在 ClientBinding 的两个接管客户端之上,补一个展示型的 Cursor。
// Cursor 走 MITM 代理接入(服务运行即恒接管),不进 ClientBinding 体系,
// 所以这里只做「界面把谁当客户端」的投影,不动 clientBindings.js 的权威模型。
// 与 clientUiSelectors.js 同规则:零依赖,可被 node --test 直接单测。
import { CLIENT_IDS } from "./clientBindings.js";

export const UI_CLIENT_CURSOR = "cursor";
export const UI_CLIENT_IDS = [UI_CLIENT_CURSOR, ...CLIENT_IDS];

// isTakeoverClient:改写用户级配置文件接管的客户端(Claude / Codex)。
// 它们的接管对同一配置源的所有形态同时生效——CLI、桌面 App、编辑器扩展。
export function isTakeoverClient(clientID) {
  return CLIENT_IDS.includes(String(clientID || ""));
}

export function isUIClient(clientID) {
  return UI_CLIENT_IDS.includes(String(clientID || ""));
}

// cursorStatusTone:值域与 clientStatusTone 一致(ok/warn/idle),侧栏与中继页共用同一套色映射。
// Cursor 没有接管开关,三态由「服务是否运行」与「是否旁路直连」决定。
export function cursorStatusTone(serviceRunning, routingMode) {
  if (!serviceRunning) return "idle";
  return routingMode === "upstream" ? "warn" : "ok";
}

export function cursorStatusText(serviceRunning, routingMode) {
  if (!serviceRunning) return "服务未启动";
  return routingMode === "upstream" ? "已旁路" : "转发中";
}
