// 「VibeOne 改过的地方」清单与启动残留提示条(纯函数层)。
// 状态都由 Go 侧 GetManagedFootprint / GetLaunchResidue 算好(internal/client/footprint.go、launch_residue.go),
// 这里只做展示映射,不重算判据。零依赖(不 import vue / wails / appState),可被 node --test 直接单测。
// 每句文案是一条完整字面量,不拼碎片——每条字面量是一个 i18n 单元。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX } from "./clientBindings.js";

const STATE_ON = "on";
const STATE_UNKNOWN = "unknown";
const RESIDUE_FOUND = "found";
// 证书判定与 cursorCaSelectors 的 canRemove 同口径:已信任(含残留)才有东西可移除。
const CA_REMOVABLE_STATES = new Set(["ok", "needs_attention"]);

const UNCHANGED = { text: "未改动", tone: "idle" };

function clientState(footprint, clientId) {
  const clients = Array.isArray(footprint?.clients) ? footprint.clients : [];
  return clients.find((state) => state?.clientId === clientId) || {};
}

function clientRow(footprint, clientId, label) {
  const state = clientState(footprint, clientId);
  if (state.snapshotBroken) return { id: clientId, label, text: "接管快照损坏，自动还原会失败并给出手工恢复的办法", tone: "danger" };
  if (state.managed) return { id: clientId, label, text: "指向本机中继", tone: "ok" };
  // 陈旧条目(旧版本停用接管不删条目,live 已不含 VibeOne 的值)不是本次接管的快照:按未改动展示。
  if (state.snapshotCaptured && !state.snapshotStale) return { id: clientId, label, text: "留有本次接管前的快照", tone: "ok" };
  return { id: clientId, label, ...UNCHANGED };
}

function cursorProxyRow(value) {
  const label = "Grok Build 代理设置";
  if (value === STATE_ON) return { id: "cursor-proxy", label, text: "仍指向本机中继", tone: "ok" };
  if (value === STATE_UNKNOWN) return { id: "cursor-proxy", label, text: "设置文件读不了，状态未知", tone: "warn" };
  return { id: "cursor-proxy", label, ...UNCHANGED };
}

function flagRow(id, label, on, text) {
  return on ? { id, label, text, tone: "ok" } : { id, label, ...UNCHANGED };
}

// footprintRows:「全部还原」会处理的各项,顺序固定。还没读到清单时返回空——那是「未知」,
// 不能列成一排「未改动」(探测类状态的默认值)。
export function footprintRows(footprint) {
  if (!footprint) return [];
  const value = footprint;
  return [
    clientRow(value, CLIENT_CLAUDE_CODE, "Claude Code"),
    clientRow(value, CLIENT_CODEX, "Codex"),
    cursorProxyRow(value.cursorProxy),
    flagRow("cursor-auth", "Grok Build 登录缓存", Boolean(value.cursorAuthBackup), "已换成本机占位登录"),
    flagRow("claude-vscode", "Claude Code VS Code 扩展", Boolean(value.claudeVSCode), "由 VibeOne 写入"),
    flagRow("claude-desktop", "Claude 桌面 App", Boolean(value.claudeDesktop), "由 VibeOne 写入"),
  ];
}

function otelRow(id, label, value) {
  if (value === STATE_ON) return { id, label, text: "已写入，指向本机用量统计", tone: "ok" };
  if (value === STATE_UNKNOWN) return { id, label, text: "状态未知", tone: "warn" };
  return { id, label, text: "未写入", tone: "idle" };
}

// otelRows:用量统计写进客户端配置的导出设置。usage 组件没就绪时 Go 侧给空串,这时不列。
export function otelRows(footprint) {
  const value = footprint || {};
  const rows = [];
  if (value.claudeOTel) rows.push(otelRow("claude-otel", "Claude Code 用量导出设置", value.claudeOTel));
  if (value.codexOTel) rows.push(otelRow("codex-otel", "Codex 用量导出设置", value.codexOTel));
  return rows;
}

const CA_TEXT = {
  ok: "已安装",
  needs_attention: "已安装，另有残留证书",
  untrusted: "未安装",
  unsupported: "此平台不支持自动安装",
  error: "无法检测",
};

// certRow:证书状态是缓存值,空串 = 本次还没探测过(未知),不能说成「未安装」。
export function certRow(state) {
  const key = String(state || "");
  return { text: CA_TEXT[key] || "未检测", canRemove: CA_REMOVABLE_STATES.has(key) };
}

// residueBanner:中继页的启动残留提示条。还没检测(空串)、干净、已关闭或服务正在启停时都不显示;
// 自启成功时残留已被重新接管覆盖,只给信息条;服务没跑时才提示去还原。
export function residueBanner(residue, { running = false, busy = false, dismissed = false } = {}) {
  if (dismissed || busy || residue?.state !== RESIDUE_FOUND) return null;
  if (running) {
    return { kind: "info", text: "上次 VibeOne 没有正常退出。这次启动已按接管开关重新接管；想撤掉全部改动，可以在「VibeOne 改过的地方」里还原。" };
  }
  return { kind: "warn", text: "上次 VibeOne 没有正常退出，留下的改动还在：部分工具可能仍指向本机中继，而中继现在没有运行。" };
}

const RESTORE_RUNNING = "会先停止服务（与点「停止服务」相同），再把 Claude Code、Codex 恢复成本次接管前的状态，删除 Grok Build 设置里仍指向本机中继的代理项、换回 Grok Build 原来的登录，并撤下 Claude 联动。\n\n接管开关保持不变，下次启动服务会重新接管。本机根证书不会移除。";
const RESTORE_STOPPED = "会把 Claude Code、Codex 恢复成本次接管前的状态，删除 Grok Build 设置里仍指向本机中继的代理项、换回 Grok Build 原来的登录，并撤下 Claude 联动。\n\n接管开关保持不变，下次启动服务会重新接管。本机根证书不会移除。";
const UNINSTALL_CLEANUP = "在「全部还原」之外，再关掉全部接管开关与 Claude 联动开关并保存，之后打开 VibeOne 也不会再接管。服务在运行时会先停止。\n\n本机根证书不会自动移除，请在本页单独移除；数据目录与界面缓存目录要在退出 VibeOne 后自己删除。";

// 备份目录与接管页 StepApply 同一来源(appdata.UsageClientBackupsRootPath),路径不翻译,按平台插值。
const BACKUP_DIR_MAC = "~/.vibeone/data/usage/clients/backups/";
const BACKUP_DIR_WINDOWS = "%USERPROFILE%\\.vibeone\\data\\usage\\clients\\backups\\";

// 各文件怎么恢复照代码说,与停止服务同一套(internal/clients/snapshot.go RestoreWithPolicy):Claude 按字段;
// Codex 的 config.toml 按字段、不支持合并的写法整份;auth.json 整份(restoreCodex);恢复前的 live 先另存进备份目录。
// 没有快照条目时两个客户端都只剥我方值(snapshot_session.go RestoreWithoutSnapshot)。整段一个模板字面量。
function restoreFilesNote(isWindows) {
  const dir = isWindows ? BACKUP_DIR_WINDOWS : BACKUP_DIR_MAC;
  return `Claude Code 的 settings.json 只还原接管写入的几项；Codex 的 config.toml 只还原接管改写和暂时移走的几项，写法不支持定向合并时整份恢复；Codex 的 auth.json 整份换回接管前的版本，接管期间重新登录或换过的 Key 不会保留。还原前的版本另存在 ${dir}。找不到接管前的快照时（例如数据目录被删过），只移除 VibeOne 写入的值。`;
}

// macOS 上与停止服务同一步(restore_all.go 的 restoreCursorFootprint),单独成段,不拼进上面的句子。
const MAC_NODE_CA_NOTE = "在 macOS 上，只有当 NODE_EXTRA_CA_CERTS 仍指向 VibeOne 证书时才会清除它。其他路径会保留。";

function withNotes(content, isWindows) {
  const withFiles = `${content}\n\n${restoreFilesNote(isWindows)}`;
  return isWindows ? withFiles : `${withFiles}\n\n${MAC_NODE_CA_NOTE}`;
}

// restoreAllModal:「全部还原」与「卸载前清理」的确认框选项(抽屉内联显示)。
export function restoreAllModal({ disableBindings = false, running = false, isWindows = false } = {}) {
  if (disableBindings) {
    return { title: "卸载前清理", kicker: "需要确认", content: withNotes(UNINSTALL_CLEANUP, isWindows), confirmText: "清理", danger: true };
  }
  const content = withNotes(running ? RESTORE_RUNNING : RESTORE_STOPPED, isWindows);
  return { title: "全部还原", kicker: "需要确认", content, confirmText: "全部还原", danger: false };
}

// 与 Cursor 页证书卡的移除确认逐字一致(同一翻译单元):Windows 的 Root 存储写入必须提权。
const REMOVE_CERT_DARWIN = "移除后 Grok Build 不再经过本机中继，Claude Code / Codex 不受影响。\n\n随时可以重新安装。";
const REMOVE_CERT_WINDOWS = "移除后 Grok Build 不再经过本机中继，Claude Code / Codex 不受影响。\n\n会弹出管理员授权（UAC）。\n\n随时可以重新安装。";

// removeCertModal:证书只能由用户单独移除,确认框说明会弹系统授权。
export function removeCertModal(isWindows) {
  return { title: "移除本机根证书", kicker: "需要系统授权", content: isWindows ? REMOVE_CERT_WINDOWS : REMOVE_CERT_DARWIN, confirmText: "移除", danger: true };
}
