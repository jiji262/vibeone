// 渠道抽屉里模型草稿的纯函数层：合并拉取结果、差异标记、批量启停。
// 与 clientBindings.js 同规则：零依赖（只引同目录纯模块），可被 node --test 直接单测。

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
