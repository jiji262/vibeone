// 渠道抽屉里模型草稿的纯函数层：合并拉取结果、差异标记、批量启停、复制命名。
// 与 clientBindings.js 同规则：零依赖（只引同目录纯模块），可被 node --test 直接单测。
import { CLIENT_CLAUDE_CODE, CLIENT_CODEX, CLIENT_IDS, normalizeClients } from "./clientBindings.js";

// 批量启用后启用数超过这个值时提示：Cursor 的模型下拉会跟着变长。
export const MANY_ENABLED_MODELS = 30;

const CLIENT_LABELS = { [CLIENT_CLAUDE_CODE]: "Claude Code", [CLIENT_CODEX]: "Codex" };

// mergeDiscoveredModels 把拉取到的模型并进草稿：已有的保留配置，新发现的默认不启用。
// 手工添加与上游暂时缺失的模型都保留，避免刷新一次就丢配置。
// createModel 由调用方注入（createEmptyProviderModel），本模块因此不依赖 appState。
export function mergeDiscoveredModels(models, options, createModel) {
  const existing = new Map(models.map((model) => [model.modelID, model]));
  const next = options.map((option) => {
    const current = existing.get(option.id);
    if (current) {
      existing.delete(option.id);
      return {
        ...current,
        displayName: current.displayName || option.displayName || option.id,
        tooltipData: current.tooltipData || option.displayName || option.id,
      };
    }
    return { ...createModel(option.id, option.displayName || option.id), enabled: false };
  });
  for (const model of existing.values()) next.push(model);
  return next;
}

// 复制名的序号从 2 起：原名算第 1 个。
const CLONE_NAME_FIRST_NUMBER = 2;

// buildCloneName 给「复制渠道」起名：在完整原名后追加「 (N)」并跳过已占用的名字（taken 是 Set）。
// 不复用 appState 的 buildNextName：它会把末尾的 -数字 当成旧序号剥掉，
// 而显示名默认就是 model ID（gpt-5、claude-sonnet-4-5），剥掉就成了别的模型名。
export function buildCloneName(taken, sourceName) {
  let next = CLONE_NAME_FIRST_NUMBER;
  while (taken.has(`${sourceName} (${next})`)) {
    next += 1;
  }
  return `${sourceName} (${next})`;
}

// 差异标记与筛选值共用一套取值：all 只用于筛选，new / missing 同时是模型行的标记。
export const DISCOVERY_ALL = "all";
export const DISCOVERY_NEW = "new";
export const DISCOVERY_MISSING = "missing";

// computeDiscoveryDiff 以合并前的草稿为基准，返回 { added, missing } 两个 model ID 集合。
// 不打标的情况返回 null：上游返回空列表、草稿原本为空（首次拉取全是新的）、与草稿完全一致。
// 差异只存在抽屉内存里，不写进模型对象，「本次未返回」只做提示，不停用也不删除。
export function computeDiscoveryDiff(models, options) {
  if (options.length === 0 || models.length === 0) return null;
  const returned = new Set(options.map((option) => option.id));
  const known = new Set(models.map((model) => model.modelID));
  const added = new Set([...returned].filter((id) => !known.has(id)));
  const missing = new Set([...known].filter((id) => !returned.has(id)));
  return added.size || missing.size ? { added, missing } : null;
}

export function discoveryMark(diff, modelID) {
  if (diff?.added.has(modelID)) return DISCOVERY_NEW;
  if (diff?.missing.has(modelID)) return DISCOVERY_MISSING;
  return "";
}

// filterByDiscovery 没有差异或选「全部」时原样返回同一个数组，正常路径的列表不受影响。
export function filterByDiscovery(models, diff, filter) {
  if (!diff || filter === DISCOVERY_ALL) return models;
  return models.filter((model) => discoveryMark(diff, model.modelID) === filter);
}

// setModelsEnabled 就地改传入列表里的模型（草稿里的响应式对象），列表外的模型不动。
export function setModelsEnabled(models, enabled) {
  for (const model of models) model.enabled = enabled;
}

// tierReferencedModels 找出被启用中的档位覆写指向、且当前仍启用的模型。
// 这些模型停用后保存会被拒（Go validateTierTarget 与前端 validateClients 同一条规则），停用前先列出来。
export function tierReferencedModels(clients, providerId, models) {
  if (!providerId) return [];
  const enabledIDs = new Set(models.filter((model) => model.enabled).map((model) => model.modelID));
  const refs = [];
  const bindings = normalizeClients(clients);
  for (const clientID of CLIENT_IDS) {
    if (!bindings[clientID].enabled) continue;
    for (const [tier, target] of Object.entries(bindings[clientID].tierOverrides)) {
      if (target.providerId === providerId && enabledIDs.has(target.modelId)) {
        refs.push({ clientID, tier, modelID: target.modelId });
      }
    }
  }
  return refs;
}

export function tierReferenceLabel(ref) {
  return `${CLIENT_LABELS[ref.clientID] || ref.clientID} · ${ref.tier} → ${ref.modelID}`;
}

export function modelsExcept(models, refs) {
  const kept = new Set(refs.map((ref) => ref.modelID));
  return models.filter((model) => !kept.has(model.modelID));
}
