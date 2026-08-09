// 旧路由 /client-editor 的查询参数迁移为新路由 /client-config 的等价查询参数。
// 与 state/clientBindings.js 共享同一份客户端 ID 白名单,用相对路径导入
// (不用 "@/" 别名)以保证本文件可被 node --test 直接单测。
import { CLIENT_IDS } from "../state/clientBindings.js";

export function resolveLegacyClientEditorRedirect(query) {
  const id = String(query?.id || "");
  const wizard = String(query?.wizard || "");
  const nextQuery = {};
  if (CLIENT_IDS.includes(id)) nextQuery.id = id;
  if (wizard === "1") nextQuery.wizard = "1";
  return { path: "/client-config", query: nextQuery };
}
