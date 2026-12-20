import { formatBytes } from "./usageFormat.js";

// 旧用量库(usage.db)转成新账本(ledger.db)前后的界面状态与文案。判据全由 Go 侧给出:转换中看健康状态里的
// action(internal/bridge/usage.go),能不能删看 storage 里 legacyDatabase 开头的两项(internal/usage/store/legacy_remove.go)。
const CONVERTING_ACTION = "converting";

// 路径与 appdata.UsageLegacyDatabasePath 一致,不翻译,按平台插值。
const LEGACY_PATH_MAC = "~/.vibeone/data/usage/usage.db";
const LEGACY_PATH_WINDOWS = "%USERPROFILE%\\.vibeone\\data\\usage\\usage.db";

export const USAGE_CONVERTING_TEXT = "旧记录正在转成占用更小的新格式，通常不到一分钟。这期间看不到用量，转完会自动显示；旧库原样保留。";

export function isUsageConverting(health) {
  return health?.agent?.action === CONVERTING_ACTION;
}

function legacyBytes(health) {
  const bytes = health?.storage?.legacyDatabaseBytes;
  return Number.isFinite(bytes) && bytes > 0 ? bytes : 0;
}

function legacyPath(isWindows) {
  return isWindows ? LEGACY_PATH_WINDOWS : LEGACY_PATH_MAC;
}

// legacyDatabaseRemovable:旧库还是转换时核对过的那一份,才当备份让用户删。
export function legacyDatabaseRemovable(health) {
  return legacyBytes(health) > 0 && health.storage.legacyDatabaseChanged !== true;
}

// legacyDatabaseText:设置页那一行的说明;没有旧库、或还没读到状态时返回空串。
export function legacyDatabaseText(health, isWindows) {
  const bytes = legacyBytes(health);
  if (!bytes) return "";
  if (!legacyDatabaseRemovable(health)) {
    return `占用 ${formatBytes(bytes)}。转换之后它又被写过，多半是旧版本的 VibeOne 又运行过，里面可能有新格式没有的记录，所以不能在这里删。确定不要的话，请退出 VibeOne 后手动删除 ${legacyPath(isWindows)}。`;
  }
  return `占用 ${formatBytes(bytes)}。里面的调用记录已全部转到新格式并逐条核对一致，现在只是一份备份，用量数字看着没问题就可以删。`;
}

// 保留与失去的内容照转换代码说(internal/usage/store/legacy_convert_facts.go、legacy_convert_verify.go)。
export function legacyRemovalModal(health, isWindows) {
  const content = `会删除 ${legacyPath(isWindows)}，释放约 ${formatBytes(legacyBytes(health))}，删除后不能恢复。\n\n新格式里已经有：每次调用的时间、模型、token、费用和所属会话。\n\n只有旧库里有：每次调用在 Claude Code、Codex 日志里的原始编号（新格式只存它的指纹），以及界面上从不显示的逐条消息时间线。\n\n删除后如果再装回旧版本的 VibeOne，旧版本看不到这些历史。`;
  return { title: "删除旧版用量库", content, confirmText: "删除", danger: true };
}

export function legacyRemovedText(result) {
  return `旧版用量库已删除，释放了 ${formatBytes(result.freedBytes)}`;
}
