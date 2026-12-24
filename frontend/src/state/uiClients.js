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

// cursorStatusTone:值域与 clientStatusTone 一致(ok/warn/danger/idle),侧栏与中继页共用同一套色映射。
// caState 来自后端 DeriveCursorCAState,取值 unsupported/error/untrusted/needs_attention/ok。
// 判定优先级:服务未启动 > 证书异常 > 旁路 > 正常。
// 证书态优先于旁路是刻意的——两者语义正交,不能合并:用户没装证书时若显示
// 「不经过中继」,他会以为是自己关的。
// untrusted 是 idle 不是 warn:只用 Claude Code / Codex 的用户从不装证书,那是「没接」不是「坏了」;
// warn 只留给装过但有残留(needs_attention)与用户自己关的旁路。
export function cursorStatusTone(serviceRunning, routingMode, caState) {
  if (!serviceRunning) return "idle";
  if (caState === "error") return "danger";
  if (caState === "untrusted") return "idle";
  if (caState === "needs_attention") return "warn";
  return routingMode === "upstream" ? "warn" : "ok";
}

export function cursorStatusText(serviceRunning, routingMode, caState) {
  if (!serviceRunning) return "服务未启动";
  if (caState === "error") return "证书状态未知";
  if (caState === "untrusted") return "未接入";
  if (caState === "needs_attention") return "检测到残留证书";
  return routingMode === "upstream" ? "不经过中继" : "转发中";
}

// cursorCaBlocksRelay:证书未安装时后端会主动清掉 Cursor 的代理设置
// (internal/client/lifecycle_start.go 的 syncCursorProxySettings),Cursor 因此直连官方,
// 我们的模型根本不会出现在它的列表里。
// 只认 untrusted:needs_attention 是「已信任 + 有残留」,代理设置照写,链路仍通;
// error 是探测失败,既不写也不清,那时我们并不知道通没通,不能替用户断言「未接入」。
export function cursorCaBlocksRelay(caState) {
  return caState === "untrusted";
}

// takeoverPaused:接管开关还开着,但服务没在跑。停止服务时接管的配置文件已恢复,
// 这时 CLI 并不走本机中继——报「接管中」是假话,报「未接管」又会让人以为开关被关了。
export function takeoverPaused(binding, serviceRunning) {
  return binding?.enabled === true && serviceRunning !== true;
}

// relayBadgeStatus:中继页顶部徽标,说的是整条链路。服务停止优先:那时三个工具都不转发,
// 先报「Cursor 不经过中继」会让人以为只有 Cursor 出了问题。其次是旁路(用户自己关的中继要先说清);
// 服务在跑但 Cursor 被证书挡在外面时只报「运行中」,不能继续报「转发中」——那时转发的只有
// Claude / Codex;也不告警——只用 CLI 的用户本来就不装证书。
export function relayBadgeStatus(serviceRunning, routingMode, caState) {
  if (!serviceRunning) return { tone: "neutral", text: "已停止" };
  if (routingMode === "upstream") return { tone: "warn", text: "Grok Build 不经过中继" };
  if (cursorCaBlocksRelay(caState)) return { tone: "accent", text: "运行中" };
  return { tone: "accent", text: "转发中" };
}
