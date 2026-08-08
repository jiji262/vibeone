// 客户端绑定纯函数层:与 Go 侧 internal/backend/server/config 的
// normalizeClients / normalizeClientBinding(types.go)与 clients_resolve.go 一一对应镜像。
// 本文件刻意零依赖(不 import wails / appState / vue),保证可被 node --test 直接单测;
// 双侧镜像铁律:改这里必须对照 Go 侧同名逻辑。

export const CLIENT_CLAUDE_CODE = "claude-code";
export const CLIENT_CODEX = "codex";
export const CLIENT_IDS = [CLIENT_CLAUDE_CODE, CLIENT_CODEX];

export const CLIENT_TIERS = {
  [CLIENT_CLAUDE_CODE]: ["haiku", "sonnet", "opus", "fable"],
  [CLIENT_CODEX]: ["main"],
};

export const CLIENT_PROVIDER_TYPE = {
  [CLIENT_CLAUDE_CODE]: "anthropic",
  [CLIENT_CODEX]: "openai",
};

export const CLIENT_DEFAULT_TIER = {
  [CLIENT_CLAUDE_CODE]: "sonnet",
  [CLIENT_CODEX]: "main",
};

export const TIER_ALIAS_PREFIX = "cursorhub-";
export const RELAY_PLACEHOLDER_KEY = "cursorhub-relay";

const CLIENT_REASONING_EFFORTS = new Set(["low", "medium", "high", "xhigh", "max"]);

function textOf(value) {
  return typeof value === "string" ? value.trim() : "";
}

function boolOf(value) {
  return value === true;
}

// tierAlias 返回写入客户端配置的稳定别名,如 cursorhub-sonnet。
export function tierAlias(tier) {
  return TIER_ALIAS_PREFIX + tier;
}

export function createEmptyClientBinding(clientID) {
  return {
    enabled: false,
    primaryProviderId: "",
    tierOverrides: {},
    reasoningEffort: clientID === CLIENT_CODEX ? "medium" : "",
    integrations: { vscodeExtension: false, desktopApp: false, skipOnboarding: false },
  };
}

// normalizeClientBinding 与 Go normalizeClientBinding 同构:
// codex 归一 reasoningEffort(非法/空 → medium),claude-code 之外清空 integrations,
// providerId 与 modelId 都为空的覆写视为「跟随主 Provider」不落盘。
export function normalizeClientBinding(clientID, source) {
  const raw = source && typeof source === "object" ? source : {};
  const next = createEmptyClientBinding(clientID);
  next.enabled = boolOf(raw.enabled);
  next.primaryProviderId = textOf(raw.primaryProviderId);
  const overrides = raw.tierOverrides && typeof raw.tierOverrides === "object" ? raw.tierOverrides : {};
  for (const tier of CLIENT_TIERS[clientID] || []) {
    const target = overrides[tier];
    if (!target || typeof target !== "object") continue;
    const providerId = textOf(target.providerId);
    const modelId = textOf(target.modelId);
    if (!providerId && !modelId) continue;
    next.tierOverrides[tier] = { providerId, modelId };
  }
  if (clientID === CLIENT_CODEX) {
    const effort = textOf(raw.reasoningEffort).toLowerCase();
    next.reasoningEffort = CLIENT_REASONING_EFFORTS.has(effort) ? effort : "medium";
  }
  if (clientID === CLIENT_CLAUDE_CODE) {
    const integrations = raw.integrations && typeof raw.integrations === "object" ? raw.integrations : {};
    next.integrations = {
      vscodeExtension: boolOf(integrations.vscodeExtension),
      desktopApp: boolOf(integrations.desktopApp),
      skipOnboarding: boolOf(integrations.skipOnboarding),
    };
  }
  return next;
}

// normalizeClients 恒返回两个固定客户端的完整绑定(未知 key 丢弃):
// UI 层始终能安全读 appState.clients["claude-code"] 而无需判空;
// 保存时两个 key 都会回传,Go 侧对禁用绑定不做引用校验,语义等价。
export function normalizeClients(source) {
  const raw = source && typeof source === "object" && !Array.isArray(source) ? source : {};
  const result = {};
  for (const clientID of CLIENT_IDS) {
    result[clientID] = normalizeClientBinding(clientID, raw[clientID]);
  }
  return result;
}

function findProviderById(providers, providerId) {
  const id = textOf(providerId);
  if (!id) return null;
  return (Array.isArray(providers) ? providers : []).find((provider) => provider?.id === id) ?? null;
}

function hasEnabledModel(provider, modelId) {
  return (provider?.models ?? []).some((model) => model?.enabled && model?.modelID === modelId);
}

// validateClients 把 Go 侧启用态校验前移到保存前,避免 SaveUserConfig 才报错;
// 错误文案与 Go 侧保持同义,便于用户对照。空串表示通过。
export function validateClients(clientsSource, providers) {
  const clients = normalizeClients(clientsSource);
  for (const clientID of CLIENT_IDS) {
    const binding = clients[clientID];
    if (!binding.enabled) continue;
    const wantType = CLIENT_PROVIDER_TYPE[clientID];
    const provider = findProviderById(providers, binding.primaryProviderId);
    if (!provider) return `客户端 ${clientID} 的主 Provider 不存在`;
    if (provider.type !== wantType) return `客户端 ${clientID} 仅支持 ${wantType} 型 Provider`;
    for (const [tier, target] of Object.entries(binding.tierOverrides)) {
      const overrideProvider = findProviderById(providers, target.providerId);
      if (!overrideProvider) return `客户端 ${clientID} 档位 ${tier} 覆写指向的 Provider 不存在`;
      if (overrideProvider.type !== wantType) return `客户端 ${clientID} 档位 ${tier} 覆写仅支持 ${wantType} 型 Provider`;
      if (!hasEnabledModel(overrideProvider, target.modelId)) return `客户端 ${clientID} 档位 ${tier} 覆写指向的模型未启用或不存在`;
    }
  }
  return "";
}

// matchTierModel 与 Go MatchTierModel 同构:已启用模型中按档位关键词命中
// (模型 ID 含 haiku/sonnet/opus/fable),无命中回退首个启用模型。
export function matchTierModel(provider, tier) {
  const models = provider?.models ?? [];
  let first = null;
  for (const model of models) {
    if (!model?.enabled) continue;
    if (!first) first = model;
    if (tier !== "main" && String(model.modelID || "").toLowerCase().includes(tier)) {
      return model;
    }
  }
  return first;
}

// resolveTierTarget 是「档位实际指向」的展示解析(不校验 enabled,供编辑态预览):
// 覆写优先,否则主 Provider 关键词匹配;任何一步解析失败返回 null,不静默降级。
export function resolveTierTarget(providers, binding, tier) {
  const normalized = binding && typeof binding === "object" ? binding : {};
  const override = normalized.tierOverrides?.[tier];
  if (override && textOf(override.providerId)) {
    const provider = findProviderById(providers, override.providerId);
    if (!provider) return null;
    const model = (provider.models ?? []).find((item) => item?.enabled && item?.modelID === override.modelId);
    return model ? { provider, model, overridden: true } : null;
  }
  const provider = findProviderById(providers, normalized.primaryProviderId);
  if (!provider) return null;
  const model = matchTierModel(provider, tier);
  return model ? { provider, model, overridden: false } : null;
}
