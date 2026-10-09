import dayjs from "dayjs";

// 设置页「用量」分区的展示文案与规整。数据形状对应 Go 侧 usage.Settings / usage.Health /
// usage.CatalogUpdateResult;这里只拼纯文本,不产出 HTML。

// id 是 usageSettings.setSourceEnabled 认的来源名,key 是 settings.sources 的字段,healthID 是 Health 里的 sourceId。
export const USAGE_SOURCE_ROWS = [
  {
    id: "claude",
    key: "claudeCode",
    healthID: "claude-code",
    label: "扫描 Claude Code 历史",
    description: "读取本机 Claude Code 的会话记录来统计用量；关闭后不再读取，已统计的数据保留。",
  },
  {
    id: "codex",
    key: "codex",
    healthID: "codex",
    label: "扫描 Codex 历史",
    description: "读取本机 Codex 的会话记录来统计用量；关闭后不再读取，已统计的数据保留。",
  },
];

// 重算范围以 internal/app 的定价维护 hook 与 runtime.RepriceStored 为准:启动与社区价格表变化时重算未定价 +
// 社区价行;内置价格表升级(随应用发布,或「检查价格表」装上新表)后另重算条目费率被修正的时段(设计文档 §4.3)。
export const PRICE_CATALOG_NOTE =
  "内置价格表随应用版本更新；点「检查价格表」会访问 GitHub 查找单独发布的价格表。内置价格表不认识的模型按 LiteLLM 社区价格表估算，标为近似。每次启动时以及社区价格表更新后，后台会重算未定价的调用和按社区价估算的调用；内置价格表升级后（随应用更新，或点「检查价格表」装上新表），内置价格被修正的那段时间里的调用也会在后台重算。其余已算出的费用不变。";

const OTEL_ENABLE_INTRO =
  "开启后，VibeOne 会在下面两个文件里写入 OTel 导出设置，让 Claude Code 与 Codex 把用量直接发到本机；关闭时撤下这段设置，恢复你原来的值。";

const STATUS_LABELS = { complete: "正常", partial: "部分完成", skipped: "已跳过", failed: "失败" };
const DATE_TIME_FORMAT = "YYYY-MM-DD HH:mm";
const DATE_FORMAT = "YYYY-MM-DD";

function text(value) {
  return typeof value === "string" ? value.trim() : "";
}

// Go 的零值时间(0001-01-01)表示「从未」,当作没有时间。
function timestamp(value) {
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}

export function sourceEnabled(settings, row) {
  return settings?.sources?.[row.key]?.enabled === true;
}

// sourceHealthText:某个来源最近一次扫描的结果,没有记录时返回空串。
export function sourceHealthText(health, healthID) {
  const entries = (Array.isArray(health?.sources) ? health.sources : []).filter((item) => item?.sourceId === healthID);
  if (entries.length === 0) return "";
  const latest = entries.reduce((best, item) => (timestamp(item.lastAttemptAt) > timestamp(best.lastAttemptAt) ? item : best));
  const success = timestamp(latest.lastSuccessAt);
  const parts = [success ? `上次成功 ${dayjs(success).format(DATE_TIME_FORMAT)}` : "还没有成功扫描过"];
  if (STATUS_LABELS[latest.status]) parts.push(STATUS_LABELS[latest.status]);
  if (text(latest.lastError)) parts.push(text(latest.lastError));
  return parts.join(" · ");
}

export function priceCatalogText(pricing) {
  const version = text(pricing?.catalogVersion);
  if (!version) return "还没有读到价格表";
  const effective = timestamp(pricing?.effectiveAt);
  return effective ? `版本 ${version} · ${dayjs(effective).format(DATE_FORMAT)} 起生效` : `版本 ${version}`;
}

export function priceCheckResultText(result) {
  if (!result) return "";
  const version = text(result.version);
  if (result.updated) return version ? `价格表已更新到 ${version}` : "价格表已更新";
  return version ? `价格表已是最新（${version}）` : "目前没有可用的价格表更新";
}

// otelEnableConfirmText:开启前的确认内容。notes 取自 onboarding.otelWriteNotes,与改动清单同源。
export function otelEnableConfirmText(notes) {
  const sections = (Array.isArray(notes) ? notes : []).map((note) => `${note.title}\n${note.body}`);
  return [OTEL_ENABLE_INTRO, ...sections].join("\n\n");
}

// otelFailureText:开关失败时如实说明。关闭被拒多半是生效期间有人改过这两个文件里的 OTel 设置
// (internal/usage/overlay 拒绝且零写入),要用户改回后重试;后端失败时会撤销已做的部分。
export function otelFailureText(enabled, reason) {
  const cause = text(reason) || "服务错误";
  if (enabled) return `实时用量统计没有开启：${cause}`;
  return `实时用量统计没有关闭：${cause}。如果你在开启期间改过 ~/.claude/settings.json 或 ~/.codex/config.toml 里的 OTel 设置，请改回后重试。`;
}
