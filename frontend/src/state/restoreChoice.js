// 停用接管的冲突三选一与恢复摘要(纯函数层)。
// 刻意零依赖(不 import vue/wails/appState),确认框与接口由调用方注入,可被 node --test 直接单测。

import { CLIENT_CODEX } from "./clientBindings.js";

// 选「恢复接管前的值」时传给后端的策略;默认策略(保留外部修改)不传,走原有接口。
export const RESTORE_POLICY_SNAPSHOT = "snapshot";
// showModal 第三个按钮的返回值。
export const MODAL_EXTRA = "extra";

const SUMMARY_LIST_LIMIT = 4;

// restoreNeedsChoice:默认策略会保留接管期间的外部修改时才给三选一;
// 预演失败或没有保留项都沿用原来的确认框。
export function restoreNeedsChoice(kept) {
  return Array.isArray(kept) && kept.length > 0;
}

// 两种策略都会撤掉仍是我方值的受管项,只在列出的项上不同。其余内容的去向按客户端如实说明
// (对照 internal/clients/snapshot.go 的 RestoreWithPolicy):Claude 只管 settings.json;
// Codex 的 config.toml 按字段恢复,auth.json 两种策略下都整份换回接管前的状态。
function choiceContent(content, kept, clientId) {
  const list = listText(kept);
  if (clientId === CLIENT_CODEX) {
    return `${content}\n\n接管期间这些项被外部改过：${list}。\n「保留外部修改」沿用它们现在的值，与停止服务时的恢复相同；「恢复接管前的值」把它们换回接管前的设置。两种方式只在这几项上不同，config.toml 里接管期间的其它修改照样保留（文件无法按字段处理时才整份恢复）；auth.json 两种方式下都整份换回接管前的状态，接管期间重新登录或换过的 Key 不会保留。`;
  }
  return `${content}\n\n接管期间这些项被外部改过：${list}。\n「保留外部修改」沿用它们现在的值，与停止服务时的恢复相同；「恢复接管前的值」把它们换回接管前的设置。两种方式只在这几项上不同，settings.json 里接管期间的其它修改照样保留（文件无法按字段处理时才整份恢复）。`;
}

function choiceModal(baseOptions, kept, clientId) {
  return {
    title: baseOptions.title,
    content: choiceContent(baseOptions.content, kept, clientId),
    confirmText: "保留外部修改",
    extraText: "恢复接管前的值",
    cancelText: "取消",
  };
}

// chooseRestorePolicy 返回 null(取消)、""(默认:保留外部修改)或 RESTORE_POLICY_SNAPSHOT。
// preview 返回默认策略下会保留的项;confirm 即 showModal;clientId 决定确认框里按哪个客户端的文件说明。
export async function chooseRestorePolicy({ clientId, preview, confirm }, baseOptions) {
  let kept = [];
  try {
    kept = await preview();
  } catch (_error) {
    kept = [];
  }
  if (!restoreNeedsChoice(kept)) {
    return (await confirm(baseOptions)) ? "" : null;
  }
  const choice = await confirm(choiceModal(baseOptions, kept, clientId));
  if (choice === MODAL_EXTRA) return RESTORE_POLICY_SNAPSHOT;
  return choice ? "" : null;
}

// runRestore:默认策略走原有接口(旧行为),只有选了「恢复接管前的值」才走带策略的接口。
export function runRestore({ restore, restoreWithPolicy }, clientId, policy) {
  return policy ? restoreWithPolicy(clientId, policy) : restore(clientId);
}

function itemsOf(value) {
  return Array.isArray(value) ? value : [];
}

function listText(items) {
  const shown = items.slice(0, SUMMARY_LIST_LIMIT).join(", ");
  return items.length > SUMMARY_LIST_LIMIT ? `${shown} 等 ${items.length} 项` : shown;
}

// restoreSummaryText:只在有值得告知的事时出文案——整份恢复、保留了外部修改、保留了接管期间的其它修改;
// 普通的字段级恢复返回空串,停用提示保持原样。
export function restoreSummaryText(summary) {
  if (!summary || typeof summary !== "object") return "";
  const parts = [];
  if (summary.mode === "whole-file") {
    parts.push(itemsOf(summary.backupFiles).length > 0
      ? "配置文件已整份恢复成本次接管前的版本，恢复前的文件已备份"
      : "配置文件已整份恢复成本次接管前的版本");
  }
  const kept = itemsOf(summary.keptExternalKeys);
  if (kept.length > 0) parts.push(`保留了外部修改：${listText(kept)}`);
  const preserved = itemsOf(summary.preservedEdits);
  if (preserved.length > 0) parts.push(`保留了接管期间的其它修改：${listText(preserved)}`);
  return parts.join(" · ");
}

// withRestoreSummary:停用成功提示后面接上摘要;没有摘要时原样返回。
export function withRestoreSummary(base, summary) {
  const suffix = restoreSummaryText(summary);
  return suffix ? `${base} · ${suffix}` : base;
}

// disableDoneText:停用接管的完成提示。只有这次真按快照恢复了(返回里带 lastRestore)才用 restoredText;
// 没有快照(停服后已丢弃)或条目陈旧只归档时文件没动,只说已停用——停用前有快照不等于这次恢复了。
export function disableDoneText(restoredText, state) {
  const summary = state?.lastRestore;
  return summary ? withRestoreSummary(restoredText, summary) : "已停用接管";
}
