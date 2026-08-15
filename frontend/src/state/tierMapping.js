// 档位映射的展示语义层:把 resolveTierTarget 的结果翻译成「这一档是怎么来的」,
// 以及一句用户读得懂的结论。与 clientBindings.js 同规则:零依赖、可被 node --test 直接单测。
import { CLIENT_CODEX, CLIENT_TIERS, resolveTierTarget, tierAlias } from "./clientBindings.js";

// 档位在界面上的说法。Codex 只有一档,不说「档」,直接说全部请求。
export const TIER_LABELS = {
  haiku: "Haiku",
  sonnet: "Sonnet",
  opus: "Opus",
  fable: "Fable",
  main: "全部请求",
};

// 四种来历,决定徽标、颜色与摘要句:
// matched  按模型名对上了这一档
// fallback 没有同名模型,退到了渠道里第一个可用模型
// override 用户手动单独指定
// missing  解析不出来(渠道没了 / 模型被禁用 / 还没选渠道)
export const PROVENANCE_TONE = { matched: "ok", override: "ok", fallback: "warn", missing: "danger" };
export const PROVENANCE_LABEL = { matched: "名称匹配", override: "单独指定", fallback: "已回退", missing: "未解析" };

// 单档客户端说「名称匹配」没有意义——它压根没有别的档可比。
export function provenanceLabel(provenance, tier) {
  if (tier === "main" && provenance === "matched") return "主渠道模型";
  return PROVENANCE_LABEL[provenance];
}

const SEVERITY = { matched: 0, override: 1, fallback: 2, missing: 3 };

export function tierLabel(tier) {
  return TIER_LABELS[tier] || tier;
}

// resolveTierRow 返回一档的完整展示数据。modelId/providerName 在 missing 态为空串,
// 调用方据此渲染错误态,不要拿空串去拼句子。
export function resolveTierRow(providers, binding, clientID, tier) {
  const target = resolveTierTarget(providers, binding, tier);
  const base = { tier, alias: tierAlias(tier), label: tierLabel(tier) };
  if (!target) {
    const overridden = Boolean(binding?.tierOverrides?.[tier]);
    return { ...base, provenance: "missing", overridden, modelId: "", providerName: "", providerHost: "" };
  }
  const modelId = String(target.model.modelID || "");
  // main 是 Codex 的唯一一档，没有关键词可对，用主渠道的模型就是它的正常状态，不算回退。
  const provenance = target.overridden
    ? "override"
    : (tier === "main" || modelId.toLowerCase().includes(tier) ? "matched" : "fallback");
  return {
    ...base,
    provenance,
    overridden: target.overridden,
    modelId,
    providerName: String(target.provider.displayName || ""),
    providerHost: hostOf(target.provider.baseURL),
  };
}

export function resolveTierRows(providers, binding, clientID) {
  return (CLIENT_TIERS[clientID] || []).map((tier) => resolveTierRow(providers, binding, clientID, tier));
}

export function hostOf(value) {
  const text = String(value || "").trim();
  if (!text) return "";
  try {
    return new URL(text).host || text;
  } catch {
    return text.replace(/^https?:\/\//, "");
  }
}

// worstRow:摘要行说哪一档,取最该被看见的那一档(未解析 > 已回退 > 单独指定 > 名称匹配)。
export function worstRow(rows) {
  return (rows || []).reduce((worst, row) => {
    if (!worst) return row;
    return SEVERITY[row.provenance] > SEVERITY[worst.provenance] ? row : worst;
  }, null);
}

export function rowsTone(rows) {
  const worst = worstRow(rows);
  return worst ? PROVENANCE_TONE[worst.provenance] : "danger";
}

// summaryText:摘要行那一句。整句用单个模板字面量拼出,不在模板里穿插文本节点,
// 否则 static-i18n-plugin 会把它拆成无法正确本地化的碎片(ru-RU 的数字变格尤其需要整句)。
export function summaryText(rows, clientID) {
  const list = rows || [];
  if (list.length === 0) return "还没有可用的映射";
  const worst = worstRow(list);
  if (worst.provenance === "missing") {
    return worst.overridden
      ? `${worst.label} 单独指定的模型已被停用或删除，这一档现在打不通`
      : "还没选渠道，或者渠道里没有已启用的模型";
  }
  if (clientID === CLIENT_CODEX) {
    return `全部请求发往 ${list[0].providerName} 的 ${list[0].modelId}`;
  }
  if (worst.provenance === "fallback") {
    return `${worst.providerName}没有名字带 ${worst.tier} 的模型，${worst.label} 档退到了 ${worst.modelId}`;
  }
  if (allSameModel(list)) {
    return `${list.length} 个档位现在都指向同一个模型，分档实际不起作用`;
  }
  const overrides = list.filter((row) => row.provenance === "override").length;
  return overrides > 0
    ? `${list.length} 个档位已对上${list[0].providerName}，其中 ${overrides} 档是你单独指定的`
    : `${list.length} 个档位都按模型名对上了${list[0].providerName}`;
}

function allSameModel(rows) {
  return rows.length > 1 && new Set(rows.map((row) => `${row.providerName}/${row.modelId}`)).size === 1;
}
