// 留空的上下文窗口 / 最大输出：展示 Go 侧 ResolveModelCapabilities 按 Cursor 路径算出的自动值与来源。
// 零依赖纯函数，可被 node --test 直接单测。数值只来自 Go，这里不复制能力表；
// 拿不到结果时一律回落到改动前的「默认」。

const TOKENS_PER_K = 1000;
const FALLBACK_LABEL = "默认";
const AUTO_SOURCES = new Set(["exact", "family", "runtime_default"]);

const FIELD_VALUE = {
  context: (view) => view.effectiveContextWindow,
  maxOutput: (view) => view.effectiveMaxOutput,
};
const FIELD_SOURCE = {
  context: (view) => view.contextSource,
  maxOutput: (view) => view.maxOutputSource,
};

// 与模型页原有的「上下文 128K」同一种写法。
export function formatTokenCount(value) {
  return `${Math.round(value / TOKENS_PER_K)}K`;
}

export function capabilityKey(type, modelID) {
  return `${type}\n${String(modelID || "").trim()}`;
}

// capabilityQueries 只带 type 与 modelID：界面只缺「留空时的自动值」，手填值由调用方照旧直接显示。
export function capabilityQueries(entries) {
  const seen = new Set();
  const queries = [];
  for (const entry of entries || []) {
    const modelID = String(entry?.modelID || "").trim();
    const key = capabilityKey(entry?.type, modelID);
    if (!modelID || seen.has(key)) continue;
    seen.add(key);
    queries.push({ type: entry.type, modelID });
  }
  return queries;
}

// buildCapabilityMap 按下标把结果对回查询；长度对不上说明契约变了，整批丢弃、回落到「默认」。
export function buildCapabilityMap(queries, views) {
  const map = new Map();
  if (!Array.isArray(views) || views.length !== queries.length) return map;
  queries.forEach((query, index) => map.set(capabilityKey(query.type, query.modelID), views[index]));
  return map;
}

// autoValue 返回某一项的自动值；来源不是能力表或运行时默认（例如用户填写）时返回 0。
function autoValue(view, field) {
  if (!view || !AUTO_SOURCES.has(FIELD_SOURCE[field](view))) return 0;
  const value = Number(FIELD_VALUE[field](view));
  return value > 0 ? value : 0;
}

function sourceLabel(source, matchedKey) {
  if (source === "exact") return "官方表";
  if (source === "family") return `按 ${String(matchedKey || "").replace(/-+$/, "")} 族推断`;
  return "未收录，用默认值";
}

export function autoTokenPlaceholder(view, field) {
  const value = autoValue(view, field);
  return value > 0 ? `自动 · ${formatTokenCount(value)}` : FALLBACK_LABEL;
}

// autoLimitsHint 写在调参面板里：两项来源相同就合并标注，不同就分别标注；没有自动值时返回空串。
// 比较的是来源码而不是文案：打包后中文文案会换成 i18n 对象，同一句话也不是同一个引用。
export function autoLimitsHint(view) {
  const context = autoValue(view, "context");
  const maxOutput = autoValue(view, "maxOutput");
  if (!context || !maxOutput) return "";
  const contextText = `上下文 ${formatTokenCount(context)}`;
  const maxOutputText = `最大输出 ${formatTokenCount(maxOutput)}`;
  if (view.contextSource === view.maxOutputSource) {
    return `自动取值（${sourceLabel(view.contextSource, view.matchedKey)}）：${contextText} · ${maxOutputText}`;
  }
  const contextSource = sourceLabel(view.contextSource, view.matchedKey);
  const maxOutputSource = sourceLabel(view.maxOutputSource, view.matchedKey);
  return `自动取值：${contextText}（${contextSource}）· ${maxOutputText}（${maxOutputSource}）`;
}

// contextLabel 给模型页的参数行：手填值照旧显示；留空时有自动值才换成数字，否则仍是「默认」。
export function contextLabel(configured, view) {
  if (configured > 0) return formatTokenCount(configured);
  const value = autoValue(view, "context");
  return value > 0 ? formatTokenCount(value) : FALLBACK_LABEL;
}
