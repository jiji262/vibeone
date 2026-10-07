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
