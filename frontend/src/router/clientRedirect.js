// 旧路由 /client-editor、/client-config、/clients?id= 迁移到每客户端一条路径的新地址。
// 与 state/clientBindings.js 共享同一份客户端 ID 白名单,用相对路径导入
// (不用 "@/" 别名)以保证本文件可被 node --test 直接单测。
import { CLIENT_CLAUDE_CODE, CLIENT_IDS } from "../state/clientBindings.js";

// 回退目标是 claude-code 而不是 cursor:这些旧地址在历史上只指向接管客户端管理页,
// 回退到 Cursor 会让老书签的语义发生漂移。
const FALLBACK_CLIENT_ID = CLIENT_CLAUDE_CODE;

export function resolveClientRoute(query) {
  const id = String(query?.id || "");
  const wizard = String(query?.wizard || "");
  const clientID = CLIENT_IDS.includes(id) ? id : FALLBACK_CLIENT_ID;
  const nextQuery = {};
  if (wizard === "1") nextQuery.wizard = "1";
  return { path: `/clients/${clientID}`, query: nextQuery };
}

// 保留旧导出名:/client-editor 的重定向仍按同一规则解析。
export const resolveLegacyClientEditorRedirect = resolveClientRoute;
